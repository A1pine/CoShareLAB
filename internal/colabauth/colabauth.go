// Package colabauth authenticates managed Google/Colab accounts for the admin
// console. It implements the OAuth 2.0 authorization-code flow with PKCE and
// registers the authenticated identity with the active provider adapter.
//
// The runtime adapter is still the simulated provider in this iteration, so
// OAuth verifies identity while capacity remains simulated. When no OAuth
// client is configured, local development can add a clearly labelled simulated
// account instead.
package colabauth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/provider"
)

// Sentinel errors mapped by the API.
var (
	ErrNotConfigured = errors.New("colabauth: OAuth client is not configured")
	ErrInvalidState  = errors.New("colabauth: invalid or expired OAuth state")
	ErrOAuth         = errors.New("colabauth: OAuth exchange failed")
	ErrDevDisabled   = errors.New("colabauth: simulated connection is disabled")
	ErrNoProvider    = errors.New("colabauth: provider cannot register accounts")
	ErrInvalidInput  = errors.New("colabauth: invalid account details")
	ErrBusy          = errors.New("colabauth: account has active sessions")
)

// Account is the admin-facing projection of a connected Colab identity.
type Account struct {
	ID             string     `json:"id"`
	Email          string     `json:"email"`
	Label          string     `json:"label"`
	Region         string     `json:"region"`
	Mode           string     `json:"mode"` // oauth | simulated
	Status         string     `json:"status"`
	ProxyID        string     `json:"proxyId,omitempty"`
	Scopes         []string   `json:"scopes,omitempty"`
	ConnectedAt    time.Time  `json:"connectedAt"`
	LastProbeAt    *time.Time `json:"lastProbeAt,omitempty"`
	ActiveSessions int        `json:"activeSessions"`
	Credits        float64    `json:"credits"`
}

type record struct {
	Account
	sealedRefreshToken string
}

type oauthState struct {
	verifier  string
	admin     string
	manual    bool
	createdAt time.Time
}

// Config wires the OAuth client and provider integration.
type Config struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	ConsoleURL   string
	Scopes       []string
	AuthURL      string
	TokenURL     string
	UserInfoURL  string
	DevMode      bool
	HTTPClient   *http.Client
	Clock        func() time.Time
	TokenKey     []byte
}

// Service owns pending OAuth states and connected accounts.
type Service struct {
	mu         sync.Mutex
	cfg        Config
	http       *http.Client
	admin      provider.AccountAdmin
	providerID string
	accounts   map[string]*record
	states     map[string]oauthState
	key        []byte
	now        func() time.Time
}

// New builds the Colab authentication service.
func New(cfg Config, adapter provider.Adapter) *Service {
	if cfg.AuthURL == "" {
		cfg.AuthURL = "https://accounts.google.com/o/oauth2/v2/auth"
	}
	if cfg.TokenURL == "" {
		cfg.TokenURL = "https://oauth2.googleapis.com/token"
	}
	if cfg.UserInfoURL == "" {
		cfg.UserInfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{"openid", "email", "profile"}
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 20 * time.Second}
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	key := cfg.TokenKey
	if len(key) != 32 {
		key = make([]byte, 32)
		_, _ = rand.Read(key)
	}
	service := &Service{
		cfg: cfg, http: cfg.HTTPClient, accounts: make(map[string]*record),
		states: make(map[string]oauthState), key: key, now: cfg.Clock,
	}
	if adapter != nil {
		service.providerID = adapter.Name()
		if admin, ok := adapter.(provider.AccountAdmin); ok {
			service.admin = admin
		}
	}
	return service
}

// Configured reports whether a real OAuth client is available.
func (s *Service) Configured() bool { return strings.TrimSpace(s.cfg.ClientID) != "" }

// DevMode reports whether simulated connections are allowed.
func (s *Service) DevMode() bool { return s.cfg.DevMode }

// Provider returns the adapter name.
func (s *Service) Provider() string { return s.providerID }

// RedirectURL is the OAuth callback to register with Google.
func (s *Service) RedirectURL() string { return s.cfg.RedirectURL }

// ConsoleURL is where the browser returns after the callback.
func (s *Service) ConsoleURL() string { return s.cfg.ConsoleURL }

// Scopes lists the requested OAuth scopes.
func (s *Service) Scopes() []string { return append([]string(nil), s.cfg.Scopes...) }

// Accounts returns connected accounts joined with live provider capacity.
func (s *Service) Accounts() []Account {
	s.mu.Lock()
	accounts := make([]Account, 0, len(s.accounts))
	for _, item := range s.accounts {
		copied := item.Account
		copied.Scopes = append([]string(nil), item.Scopes...)
		accounts = append(accounts, copied)
	}
	s.mu.Unlock()

	details := map[string]provider.AccountView{}
	if s.admin != nil {
		if inventory, err := s.admin.Inventory(context.Background()); err == nil {
			for _, account := range inventory.Accounts {
				details[account.ID] = account
			}
		}
	}
	for i := range accounts {
		if detail, ok := details[accounts[i].ID]; ok {
			accounts[i].ActiveSessions = detail.ActiveSessions
			accounts[i].Credits = detail.Credits
			accounts[i].Status = "connected"
			if detail.ActiveSessions > 0 {
				accounts[i].Status = "busy"
			}
		} else {
			accounts[i].Status = "detached"
		}
	}
	sort.Slice(accounts, func(i, j int) bool {
		return accounts[i].ConnectedAt.After(accounts[j].ConnectedAt)
	})
	return accounts
}

// Start creates an automatic authorization URL. The callback completes the
// exchange immediately.
func (s *Service) Start(admin string) (string, error) {
	return s.start(admin, false)
}

// StartManual creates an authorization URL whose callback page shows the
// callback link instead of completing the exchange. The admin pastes the link
// back for ManualComplete.
func (s *Service) StartManual(admin string) (string, error) {
	return s.start(admin, true)
}

func (s *Service) start(admin string, manual bool) (string, error) {
	if !s.Configured() {
		return "", ErrNotConfigured
	}
	state, err := randomToken(24)
	if err != nil {
		return "", err
	}
	verifier, err := randomToken(32)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	s.mu.Lock()
	s.states[state] = oauthState{verifier: verifier, admin: admin, manual: manual, createdAt: s.now()}
	s.mu.Unlock()

	query := url.Values{}
	query.Set("client_id", s.cfg.ClientID)
	query.Set("redirect_uri", s.cfg.RedirectURL)
	query.Set("response_type", "code")
	query.Set("scope", strings.Join(s.cfg.Scopes, " "))
	query.Set("state", state)
	query.Set("code_challenge", challenge)
	query.Set("code_challenge_method", "S256")
	query.Set("access_type", "offline")
	query.Set("prompt", "consent")
	query.Set("include_granted_scopes", "true")
	return s.cfg.AuthURL + "?" + query.Encode(), nil
}

// ManualState reports whether a pending state was created for manual copy-back.
func (s *Service) ManualState(state string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending, ok := s.states[state]
	return ok && pending.manual && !s.now().After(pending.createdAt.Add(10*time.Minute))
}

// Complete exchanges an authorization code and registers the account.
func (s *Service) Complete(ctx context.Context, code, state string) (Account, error) {
	s.mu.Lock()
	pending, ok := s.states[state]
	if ok {
		delete(s.states, state)
	}
	s.mu.Unlock()
	if !ok || s.now().After(pending.createdAt.Add(10*time.Minute)) {
		return Account{}, ErrInvalidState
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("client_id", s.cfg.ClientID)
	form.Set("redirect_uri", s.cfg.RedirectURL)
	form.Set("code_verifier", pending.verifier)
	if s.cfg.ClientSecret != "" {
		form.Set("client_secret", s.cfg.ClientSecret)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.TokenURL,
		strings.NewReader(form.Encode()))
	if err != nil {
		return Account{}, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := s.http.Do(request)
	if err != nil {
		return Account{}, fmt.Errorf("%w: %v", ErrOAuth, err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if response.StatusCode != http.StatusOK {
		return Account{}, fmt.Errorf("%w: token endpoint %d", ErrOAuth, response.StatusCode)
	}
	var token struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		Scope        string `json:"scope"`
	}
	if err := json.Unmarshal(raw, &token); err != nil || token.AccessToken == "" {
		return Account{}, fmt.Errorf("%w: invalid token response", ErrOAuth)
	}

	user, err := s.userInfo(ctx, token.AccessToken)
	if err != nil {
		return Account{}, err
	}
	identity := user.Sub
	if identity == "" {
		identity = user.Email
	}
	if identity == "" {
		return Account{}, fmt.Errorf("%w: identity has no subject or email", ErrOAuth)
	}
	id := "acc_colab_" + sha256Hex(identity)[:12]
	scopes := strings.Fields(token.Scope)
	if len(scopes) == 0 {
		scopes = append([]string(nil), s.cfg.Scopes...)
	}
	label := strings.TrimSpace(user.Name)
	if label == "" {
		label = user.Email
	}

	if s.admin == nil {
		return Account{}, ErrNoProvider
	}
	if !s.providerHas(id) {
		if err := s.admin.AddAccount(provider.AccountConfig{
			ID: id, Label: label, Region: "oauth", Credits: 100, Eligible: allGPUs(),
		}); err != nil {
			return Account{}, err
		}
	}

	now := s.now()
	sealed, _ := s.seal(token.RefreshToken)
	s.mu.Lock()
	existing, ok := s.accounts[id]
	if !ok {
		existing = &record{Account: Account{ID: id, Credits: 100}}
		s.accounts[id] = existing
	}
	existing.Email = user.Email
	existing.Label = label
	existing.Region = "oauth"
	existing.Mode = "oauth"
	existing.Status = "connected"
	existing.Scopes = scopes
	existing.ConnectedAt = now
	existing.sealedRefreshToken = sealed
	public := existing.Account
	s.mu.Unlock()
	return public, nil
}

// DevConnect registers a simulated account for local development.
func (s *Service) DevConnect(_ context.Context, email, label, region string) (Account, error) {
	if !s.cfg.DevMode {
		return Account{}, ErrDevDisabled
	}
	if s.admin == nil {
		return Account{}, ErrNoProvider
	}
	email = strings.TrimSpace(strings.ToLower(email))
	if !strings.Contains(email, "@") {
		return Account{}, ErrInvalidInput
	}
	if strings.TrimSpace(region) == "" {
		region = "local"
	}
	if strings.TrimSpace(label) == "" {
		label = email
	}
	id := "acc_sim_" + sha256Hex(email)[:10]
	if !s.providerHas(id) {
		if err := s.admin.AddAccount(provider.AccountConfig{
			ID: id, Label: label, Region: region, Credits: 100, Eligible: allGPUs(),
		}); err != nil {
			return Account{}, err
		}
	}
	now := s.now()
	s.mu.Lock()
	existing, ok := s.accounts[id]
	if !ok {
		existing = &record{Account: Account{ID: id, Credits: 100}}
		s.accounts[id] = existing
	}
	existing.Email = email
	existing.Label = label
	existing.Region = region
	existing.Mode = "simulated"
	existing.Status = "connected"
	existing.ConnectedAt = now
	public := existing.Account
	s.mu.Unlock()
	return public, nil
}

// ConnectCLI registers an identity already authenticated by the official
// google-colab-cli. The CLI owns the token; the platform stores only metadata.
func (s *Service) ConnectCLI(email, label, region string) (Account, error) {
	email = strings.TrimSpace(strings.ToLower(email))
	if strings.TrimSpace(label) == "" {
		if email != "" {
			label = email
		} else {
			label = "Colab CLI"
		}
	}
	if strings.TrimSpace(region) == "" {
		region = "local"
	}
	identity := email
	if identity == "" {
		identity = label
	}
	if s.admin == nil {
		return Account{}, ErrNoProvider
	}
	id := "acc_cli_" + sha256Hex(identity)[:12]
	if !s.providerHas(id) {
		if err := s.admin.AddAccount(provider.AccountConfig{
			ID: id, Label: label, Region: region, Credits: 100, Eligible: allGPUs(),
		}); err != nil {
			return Account{}, err
		}
	}
	now := s.now()
	s.mu.Lock()
	existing, ok := s.accounts[id]
	if !ok {
		existing = &record{Account: Account{ID: id, Credits: 100}}
		s.accounts[id] = existing
	}
	existing.Email = email
	existing.Label = label
	existing.Region = region
	existing.Mode = "cli"
	existing.Status = "connected"
	existing.ConnectedAt = now
	public := existing.Account
	s.mu.Unlock()
	return public, nil
}

// AssignProxy binds (or clears) the egress proxy used by this account.
func (s *Service) AssignProxy(id, proxyID string) (Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.accounts[id]
	if !ok {
		return Account{}, fmt.Errorf("colabauth: account %q not found", id)
	}
	item.ProxyID = strings.TrimSpace(proxyID)
	return item.Account, nil
}

// Probe refreshes the external credit balance and returns the account.
func (s *Service) Probe(ctx context.Context, id string) (Account, error) {
	s.mu.Lock()
	item, ok := s.accounts[id]
	s.mu.Unlock()
	if !ok {
		return Account{}, fmt.Errorf("colabauth: account %q not found", id)
	}
	if s.admin == nil {
		return Account{}, ErrNoProvider
	}
	usage, err := s.admin.ProbeUsage(ctx, id)
	if err != nil {
		s.mu.Lock()
		item.Status = "error"
		s.mu.Unlock()
		return Account{}, err
	}
	now := s.now()
	s.mu.Lock()
	item.LastProbeAt = &now
	item.Credits = usage.CreditsRemaining
	item.Status = "connected"
	public := item.Account
	s.mu.Unlock()
	return public, nil
}

// Disconnect unregisters an account. Accounts with live sessions are refused.
func (s *Service) Disconnect(id string) error {
	s.mu.Lock()
	_, ok := s.accounts[id]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("colabauth: account %q not found", id)
	}
	if s.admin != nil {
		if err := s.admin.RemoveAccount(id); err != nil {
			if strings.Contains(err.Error(), "active sessions") {
				return ErrBusy
			}
			return err
		}
	}
	s.mu.Lock()
	delete(s.accounts, id)
	s.mu.Unlock()
	return nil
}

func (s *Service) providerHas(id string) bool {
	if s.admin == nil {
		return false
	}
	inventory, err := s.admin.Inventory(context.Background())
	if err != nil {
		return false
	}
	for _, account := range inventory.Accounts {
		if account.ID == id {
			return true
		}
	}
	return false
}

type googleUser struct {
	Sub   string `json:"sub"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

func (s *Service) userInfo(ctx context.Context, accessToken string) (googleUser, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.UserInfoURL, nil)
	if err != nil {
		return googleUser{}, err
	}
	request.Header.Set("Authorization", "Bearer "+accessToken)
	response, err := s.http.Do(request)
	if err != nil {
		return googleUser{}, fmt.Errorf("%w: userinfo: %v", ErrOAuth, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return googleUser{}, fmt.Errorf("%w: userinfo %d", ErrOAuth, response.StatusCode)
	}
	var user googleUser
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&user); err != nil {
		return googleUser{}, fmt.Errorf("%w: userinfo decode", ErrOAuth)
	}
	return user, nil
}

func (s *Service) seal(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(value), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func randomToken(size int) (string, error) {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func allGPUs() []domain.GPUModel {
	return []domain.GPUModel{domain.GPUT4, domain.GPUL4, domain.GPUA100, domain.GPUG4, domain.GPUH100}
}
