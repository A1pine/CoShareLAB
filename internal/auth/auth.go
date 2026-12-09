// Package auth owns user accounts, password verification and bearer tokens.
// Accounts are persisted as salted PBKDF2 hashes in a 0600 JSON file; plaintext
// passwords exist only in the one-time bootstrap credential report.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Role is the platform-wide account role.
type Role string

const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// User is the public projection of an account.
type User struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName"`
	Role        Role      `json:"role"`
	Disabled    bool      `json:"disabled"`
	CreatedAt   time.Time `json:"createdAt"`
}

// Spec describes an account to create when it is missing.
type Spec struct {
	Username    string
	DisplayName string
	Role        Role
}

// Credential is returned exactly once, when an account is created.
type Credential struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     Role   `json:"role"`
}

// Sentinel errors.
var (
	ErrInvalidCredentials = errors.New("auth: invalid username or password")
	ErrUnauthorized       = errors.New("auth: missing or invalid token")
	ErrConflict           = errors.New("auth: username already exists")
	ErrUserNotFound       = errors.New("auth: user not found")
	ErrLastAdmin          = errors.New("auth: cannot remove the last active admin")
)

const (
	iterations = 210_000
	keyLength  = 32
	saltLength = 16
)

type account struct {
	User      User
	Salt      []byte
	Hash      []byte
	CreatedAt time.Time
}

type persistedAccount struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName"`
	Role        Role      `json:"role"`
	Disabled    bool      `json:"disabled"`
	Salt        string    `json:"salt"`
	Hash        string    `json:"hash"`
	CreatedAt   time.Time `json:"createdAt"`
}

type persistedFile struct {
	Version  int                `json:"version"`
	Accounts []persistedAccount `json:"accounts"`
}

type session struct {
	username  string
	expiresAt time.Time
}

// Service is an in-memory session store backed by a JSON account file.
type Service struct {
	mu       sync.Mutex
	accounts map[string]*account // lower-case username
	byID     map[string]*account
	tokens   map[string]session // sha256(token) -> session
	path     string
	ttl      time.Duration
	now      func() time.Time
}

// Option customizes a Service, primarily for tests.
type Option func(*Service)

// WithTTL changes the bearer token lifetime.
func WithTTL(ttl time.Duration) Option { return func(s *Service) { s.ttl = ttl } }

// WithClock injects a clock for expiry tests.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// LoadOrCreate reads accounts from path and creates any missing specs. The
// returned credentials are non-empty only for accounts created in this call.
func LoadOrCreate(path string, specs []Spec, options ...Option) (*Service, []Credential, error) {
	service := &Service{
		accounts: make(map[string]*account),
		byID:     make(map[string]*account),
		tokens:   make(map[string]session),
		path:     path,
		ttl:      12 * time.Hour,
		now:      time.Now,
	}
	for _, option := range options {
		option(service)
	}
	if service.ttl <= 0 {
		service.ttl = 12 * time.Hour
	}

	if path != "" {
		if err := service.load(); err != nil {
			return nil, nil, err
		}
	}

	seen := make(map[string]bool, len(specs))
	credentials := make([]Credential, 0)
	for _, spec := range specs {
		username := normalizeUsername(spec.Username)
		if username == "" {
			return nil, nil, fmt.Errorf("auth: empty username in spec")
		}
		if seen[username] {
			return nil, nil, fmt.Errorf("auth: duplicate username %q", username)
		}
		seen[username] = true
		if _, exists := service.accounts[username]; exists {
			continue
		}
		if spec.Role != RoleAdmin && spec.Role != RoleMember {
			return nil, nil, fmt.Errorf("auth: invalid role %q", spec.Role)
		}
		password, err := generatePassword()
		if err != nil {
			return nil, nil, err
		}
		account, err := newAccount(spec.Username, spec.DisplayName, spec.Role, password, service.now())
		if err != nil {
			return nil, nil, err
		}
		service.accounts[username] = account
		service.byID[account.User.ID] = account
		credentials = append(credentials, Credential{
			Username: account.User.Username, Password: password, Role: account.User.Role,
		})
	}

	if path != "" && len(credentials) > 0 {
		if err := service.save(); err != nil {
			return nil, nil, err
		}
	}
	return service, credentials, nil
}

// Login verifies credentials and issues a bearer token.
func (s *Service) Login(username, password string) (string, User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	account, ok := s.accounts[normalizeUsername(username)]
	if !ok || account.User.Disabled {
		return "", User{}, ErrInvalidCredentials
	}
	if !verifyPassword(account, password) {
		return "", User{}, ErrInvalidCredentials
	}
	token, err := newToken()
	if err != nil {
		return "", User{}, err
	}
	s.tokens[tokenKey(token)] = session{
		username:  account.User.Username,
		expiresAt: s.now().Add(s.ttl),
	}
	return token, account.User, nil
}

// Authenticate resolves a token to its user.
func (s *Service) Authenticate(token string) (User, bool) {
	if token == "" {
		return User{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := tokenKey(token)
	entry, ok := s.tokens[key]
	if !ok {
		return User{}, false
	}
	if s.now().After(entry.expiresAt) {
		delete(s.tokens, key)
		return User{}, false
	}
	account, ok := s.accounts[normalizeUsername(entry.username)]
	if !ok || account.User.Disabled {
		delete(s.tokens, key)
		return User{}, false
	}
	return account.User, true
}

// CreateUser adds an account and returns its one-time plaintext password.
func (s *Service) CreateUser(spec Spec) (User, string, error) {
	username := normalizeUsername(spec.Username)
	if username == "" {
		return User{}, "", fmt.Errorf("auth: username is required")
	}
	if spec.Role != RoleAdmin && spec.Role != RoleMember {
		return User{}, "", fmt.Errorf("auth: invalid role %q", spec.Role)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.accounts[username]; exists {
		return User{}, "", ErrConflict
	}
	password, err := generatePassword()
	if err != nil {
		return User{}, "", err
	}
	account, err := newAccount(spec.Username, spec.DisplayName, spec.Role, password, s.now())
	if err != nil {
		return User{}, "", err
	}
	s.accounts[username] = account
	s.byID[account.User.ID] = account
	if err := s.persistLocked(); err != nil {
		delete(s.accounts, username)
		delete(s.byID, account.User.ID)
		return User{}, "", err
	}
	return account.User, password, nil
}

// UpdateUser changes the role or disabled flag. Disabling revokes tokens.
func (s *Service) UpdateUser(username string, role *Role, disabled *bool) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	account, ok := s.accounts[normalizeUsername(username)]
	if !ok {
		return User{}, ErrUserNotFound
	}
	if role != nil {
		if *role != RoleAdmin && *role != RoleMember {
			return User{}, fmt.Errorf("auth: invalid role %q", *role)
		}
		if account.User.Role == RoleAdmin && *role != RoleAdmin && !s.hasOtherAdminLocked(account.User.Username) {
			return User{}, ErrLastAdmin
		}
		account.User.Role = *role
	}
	if disabled != nil && account.User.Disabled != *disabled {
		if *disabled && account.User.Role == RoleAdmin && !s.hasOtherAdminLocked(account.User.Username) {
			return User{}, ErrLastAdmin
		}
		account.User.Disabled = *disabled
		if *disabled {
			s.revokeUserTokensLocked(account.User.Username)
		}
	}
	if err := s.persistLocked(); err != nil {
		return User{}, err
	}
	return account.User, nil
}

// ResetPassword rotates an account password and revokes its sessions.
func (s *Service) ResetPassword(username string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	account, ok := s.accounts[normalizeUsername(username)]
	if !ok {
		return "", ErrUserNotFound
	}
	password, err := generatePassword()
	if err != nil {
		return "", err
	}
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash, err := hashPassword(password, salt)
	if err != nil {
		return "", err
	}
	account.Salt, account.Hash = salt, hash
	s.revokeUserTokensLocked(account.User.Username)
	if err := s.persistLocked(); err != nil {
		return "", err
	}
	return password, nil
}

// DeleteUser removes an account unless it is the last active admin.
func (s *Service) DeleteUser(username string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	normalized := normalizeUsername(username)
	account, ok := s.accounts[normalized]
	if !ok {
		return ErrUserNotFound
	}
	if account.User.Role == RoleAdmin && !s.hasOtherAdminLocked(account.User.Username) {
		return ErrLastAdmin
	}
	delete(s.accounts, normalized)
	delete(s.byID, account.User.ID)
	s.revokeUserTokensLocked(account.User.Username)
	return s.persistLocked()
}

// Logout revokes a token.
func (s *Service) Logout(token string) {
	if token == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tokens, tokenKey(token))
}

// ListUsers returns the public account directory sorted by username.
func (s *Service) ListUsers() []User {
	s.mu.Lock()
	defer s.mu.Unlock()
	users := make([]User, 0, len(s.accounts))
	for _, account := range s.accounts {
		users = append(users, account.User)
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Username < users[j].Username })
	return users
}

// UserByUsername returns one public account.
func (s *Service) UserByUsername(username string) (User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	account, ok := s.accounts[normalizeUsername(username)]
	if !ok {
		return User{}, false
	}
	return account.User, true
}

func (s *Service) load() error {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("auth: read accounts: %w", err)
	}
	var file persistedFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return fmt.Errorf("auth: decode accounts: %w", err)
	}
	if file.Version != 1 {
		return fmt.Errorf("auth: unsupported account file version %d", file.Version)
	}
	for _, entry := range file.Accounts {
		salt, err := base64.StdEncoding.DecodeString(entry.Salt)
		if err != nil {
			return fmt.Errorf("auth: corrupt salt for %s: %w", entry.Username, err)
		}
		hash, err := base64.StdEncoding.DecodeString(entry.Hash)
		if err != nil {
			return fmt.Errorf("auth: corrupt hash for %s: %w", entry.Username, err)
		}
		account := &account{
			User: User{
				ID: entry.ID, Username: entry.Username, DisplayName: entry.DisplayName,
				Role: entry.Role, Disabled: entry.Disabled, CreatedAt: entry.CreatedAt,
			},
			Salt: salt, Hash: hash, CreatedAt: entry.CreatedAt,
		}
		username := normalizeUsername(entry.Username)
		s.accounts[username] = account
		s.byID[entry.ID] = account
	}
	return nil
}

func (s *Service) save() error {
	file := persistedFile{Version: 1, Accounts: make([]persistedAccount, 0, len(s.accounts))}
	for _, account := range s.accounts {
		file.Accounts = append(file.Accounts, persistedAccount{
			ID: account.User.ID, Username: account.User.Username,
			DisplayName: account.User.DisplayName, Role: account.User.Role,
			Disabled:  account.User.Disabled,
			Salt:      base64.StdEncoding.EncodeToString(account.Salt),
			Hash:      base64.StdEncoding.EncodeToString(account.Hash),
			CreatedAt: account.User.CreatedAt,
		})
	}
	sort.Slice(file.Accounts, func(i, j int) bool { return file.Accounts[i].Username < file.Accounts[j].Username })
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("auth: encode accounts: %w", err)
	}
	dir := filepath.Dir(s.path)
	if dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("auth: create account directory: %w", err)
		}
	}
	temp, err := os.CreateTemp(dir, ".accounts-*.tmp")
	if err != nil {
		return fmt.Errorf("auth: create temp accounts: %w", err)
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(raw); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempName, s.path)
}

func (s *Service) persistLocked() error {
	if s.path == "" {
		return nil
	}
	return s.save()
}

func (s *Service) hasOtherAdminLocked(username string) bool {
	for _, candidate := range s.accounts {
		if candidate.User.Role == RoleAdmin && !candidate.User.Disabled &&
			normalizeUsername(candidate.User.Username) != normalizeUsername(username) {
			return true
		}
	}
	return false
}

func (s *Service) revokeUserTokensLocked(username string) {
	normalized := normalizeUsername(username)
	for key, entry := range s.tokens {
		if normalizeUsername(entry.username) == normalized {
			delete(s.tokens, key)
		}
	}
}

func newAccount(username, displayName string, role Role, password string, now time.Time) (*account, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	hash, err := hashPassword(password, salt)
	if err != nil {
		return nil, err
	}
	if displayName == "" {
		displayName = username
	}
	return &account{
		User: User{
			ID: newID("usr"), Username: normalizeUsername(username),
			DisplayName: displayName, Role: role, CreatedAt: now,
		},
		Salt: salt, Hash: hash, CreatedAt: now,
	}, nil
}

func hashPassword(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, iterations, keyLength)
}

func verifyPassword(account *account, password string) bool {
	candidate, err := hashPassword(password, account.Salt)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(candidate, account.Hash) == 1
}

func generatePassword() (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func newToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func newID(prefix string) string {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(raw)
}

func tokenKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func normalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}
