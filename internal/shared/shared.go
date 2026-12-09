// Package shared manages platform-hosted shared folders for notebook imports.
// A folder has an owner, a provider label (local or Google Drive mount) and an
// explicit read/write ACL. File resolution is confined to the folder root.
package shared

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Provider labels the backing store. "gdrive" means the path is a Drive
// directory mounted on the backend host.
type Provider string

const (
	ProviderLocal  Provider = "local"
	ProviderGDrive Provider = "gdrive"
)

// Permission is a folder ACL level.
type Permission string

const (
	PermissionRead  Permission = "read"
	PermissionWrite Permission = "write"
)

// Sentinel errors.
var (
	ErrFolderNotFound = errors.New("shared: folder not found")
	ErrInvalidPath    = errors.New("shared: invalid folder path")
	ErrForbidden      = errors.New("shared: permission denied")
	ErrUnsafePath     = errors.New("shared: unsafe file path")
	ErrNotAFile       = errors.New("shared: not a regular file")
)

const maxFileSize = 32 << 20 // 32 MB

// File is one imported candidate.
type File struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

// Folder is the public projection of a shared directory.
type Folder struct {
	ID        string                `json:"id"`
	Name      string                `json:"name"`
	Provider  Provider              `json:"provider"`
	Path      string                `json:"path"`
	OwnerID   string                `json:"ownerId"`
	ACL       map[string]Permission `json:"acl"`
	CreatedAt time.Time             `json:"createdAt"`
}

// Manager owns the shared folder registry.
type Manager struct {
	mu      sync.RWMutex
	folders map[string]*Folder
	now     func() time.Time
}

// New creates an empty manager.
func New() *Manager {
	return &Manager{folders: make(map[string]*Folder), now: time.Now}
}

// Add registers a folder after validating that the directory exists.
func (m *Manager) Add(owner, name, path string, provider Provider) (Folder, error) {
	clean, err := resolveRoot(path)
	if err != nil {
		return Folder{}, err
	}
	info, err := os.Stat(clean)
	if err != nil || !info.IsDir() {
		return Folder{}, ErrInvalidPath
	}
	if provider != ProviderLocal && provider != ProviderGDrive {
		return Folder{}, ErrInvalidPath
	}
	if name = strings.TrimSpace(name); name == "" {
		name = filepath.Base(clean)
	}
	folder := &Folder{
		ID: "shr_" + randomHex(8), Name: name, Provider: provider, Path: clean,
		OwnerID: owner, ACL: map[string]Permission{}, CreatedAt: m.now(),
	}
	m.mu.Lock()
	m.folders[folder.ID] = folder
	m.mu.Unlock()
	return clone(folder), nil
}

// SetPermission grants or replaces a user's access. An empty permission revokes.
func (m *Manager) SetPermission(folderID, userID string, permission Permission) (Folder, error) {
	userID = strings.ToLower(strings.TrimSpace(userID))
	if userID == "" {
		return Folder{}, ErrForbidden
	}
	if permission != "" && permission != PermissionRead && permission != PermissionWrite {
		return Folder{}, ErrForbidden
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	folder, ok := m.folders[folderID]
	if !ok {
		return Folder{}, ErrFolderNotFound
	}
	if permission == "" {
		delete(folder.ACL, userID)
	} else {
		if folder.ACL == nil {
			folder.ACL = map[string]Permission{}
		}
		folder.ACL[userID] = permission
	}
	return clone(folder), nil
}

// Delete removes a folder from the registry (files are untouched).
func (m *Manager) Delete(folderID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.folders[folderID]; !ok {
		return ErrFolderNotFound
	}
	delete(m.folders, folderID)
	return nil
}

// Get returns a folder by ID.
func (m *Manager) Get(folderID string) (Folder, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	folder, ok := m.folders[folderID]
	if !ok {
		return Folder{}, false
	}
	return clone(folder), true
}

// ListAll returns all folders, newest first (admin view).
func (m *Manager) ListAll() []Folder {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Folder, 0, len(m.folders))
	for _, folder := range m.folders {
		out = append(out, clone(folder))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// ListForUser returns folders the user owns or can read.
func (m *Manager) ListForUser(userID string) []Folder {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Folder, 0)
	for _, folder := range m.folders {
		if folder.OwnerID == userID {
			out = append(out, clone(folder))
			continue
		}
		if _, ok := folder.ACL[userID]; ok {
			out = append(out, clone(folder))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// CanAccess reports whether the user owns or has an ACL entry.
func (m *Manager) CanAccess(folderID, userID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	folder, ok := m.folders[folderID]
	if !ok {
		return false
	}
	if folder.OwnerID == userID {
		return true
	}
	_, ok = folder.ACL[userID]
	return ok
}

// ListFiles returns regular files directly under the folder root.
func (m *Manager) ListFiles(folderID, userID string) ([]File, error) {
	m.mu.RLock()
	folder, ok := m.folders[folderID]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrFolderNotFound
	}
	if !canRead(folder, userID) {
		return nil, ErrForbidden
	}
	entries, err := os.ReadDir(folder.Path)
	if err != nil {
		return nil, err
	}
	out := make([]File, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxFileSize {
			continue
		}
		out = append(out, File{Name: entry.Name(), Size: info.Size(), ModTime: info.ModTime()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ReadFile reads a single regular file after ACL and traversal checks.
func (m *Manager) ReadFile(folderID, userID, name string) ([]byte, error) {
	m.mu.RLock()
	folder, ok := m.folders[folderID]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrFolderNotFound
	}
	if !canRead(folder, userID) {
		return nil, ErrForbidden
	}
	if strings.ContainsAny(name, "/\\") {
		return nil, ErrUnsafePath
	}
	clean := filepath.Clean(name)
	if clean == "." || clean == ".." || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return nil, ErrUnsafePath
	}
	full := filepath.Join(folder.Path, clean)
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		return nil, ErrNotAFile
	}
	rootResolved, err := filepath.EvalSymlinks(folder.Path)
	if err != nil {
		return nil, ErrInvalidPath
	}
	if resolved != rootResolved && !strings.HasPrefix(resolved, rootResolved+string(filepath.Separator)) {
		return nil, ErrUnsafePath
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return nil, ErrNotAFile
	}
	if info.Size() > maxFileSize {
		return nil, fmt.Errorf("shared: file exceeds %d bytes", maxFileSize)
	}
	return os.ReadFile(resolved)
}

func canRead(folder *Folder, userID string) bool {
	if folder.OwnerID == userID {
		return true
	}
	_, ok := folder.ACL[userID]
	return ok
}

func resolveRoot(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", ErrInvalidPath
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", ErrInvalidPath
	}
	return filepath.Clean(abs), nil
}

func clone(folder *Folder) Folder {
	out := *folder
	out.ACL = make(map[string]Permission, len(folder.ACL))
	for user, permission := range folder.ACL {
		out.ACL[user] = permission
	}
	return out
}

func randomHex(size int) string {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(raw)
}
