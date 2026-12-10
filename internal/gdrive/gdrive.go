// Package gdrive manages a Google Drive mount on the backend host through
// rclone. It exposes explicit status and mount/unmount operations; mounting
// requires rclone plus a working FUSE implementation (macFUSE on macOS).
package gdrive

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Sentinel errors.
var (
	ErrRcloneMissing = errors.New("gdrive: rclone is not installed")
	ErrRemoteMissing = errors.New("gdrive: remote is not configured")
	ErrInvalidInput  = errors.New("gdrive: invalid remote or mount path")
	ErrMountFailed   = errors.New("gdrive: mount failed")
)

// Config wires the manager. Remote and MountPath are mutable at runtime.
type Config struct {
	Rclone    string
	Remote    string
	MountPath string
	Timeout   time.Duration
	Clock     func() time.Time
}

// Status is the admin-facing mount state.
type Status struct {
	RcloneInstalled  bool      `json:"rcloneInstalled"`
	Version          string    `json:"version,omitempty"`
	Remotes          []string  `json:"remotes"`
	Remote           string    `json:"remote"`
	MountPath        string    `json:"mountPath"`
	RemoteConfigured bool      `json:"remoteConfigured"`
	Mounted          bool      `json:"mounted"`
	LastError        string    `json:"error,omitempty"`
	CheckedAt        time.Time `json:"checkedAt"`
	InstallHint      string    `json:"installHint"`
	RemoteHint       string    `json:"remoteHint"`
	FuseHint         string    `json:"fuseHint"`
}

// Manager owns the mount configuration and rclone operations.
type Manager struct {
	mu        sync.Mutex
	rclone    string
	remote    string
	mountPath string
	timeout   time.Duration
	now       func() time.Time
}

// New resolves the rclone path and applies defaults.
func New(cfg Config) *Manager {
	if cfg.Rclone == "" {
		cfg.Rclone = "rclone"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	binary, _ := exec.LookPath(cfg.Rclone)
	if cfg.Remote == "" {
		cfg.Remote = "gdrive"
	}
	if cfg.MountPath == "" {
		cfg.MountPath = "~/Google Drive/CoShareLAB"
	}
	return &Manager{
		rclone: binary, remote: strings.TrimSuffix(cfg.Remote, ":"),
		mountPath: expandHome(cfg.MountPath), timeout: cfg.Timeout, now: cfg.Clock,
	}
}

// Configure changes remote/mount path without mounting.
func (m *Manager) Configure(remote, mountPath string) (Status, error) {
	remote = strings.TrimSuffix(strings.TrimSpace(remote), ":")
	path := expandHome(strings.TrimSpace(mountPath))
	if remote == "" || path == "" || strings.ContainsAny(remote, " /\\") {
		return Status{}, ErrInvalidInput
	}
	m.mu.Lock()
	m.remote = remote
	m.mountPath = path
	m.mu.Unlock()
	return m.Status(context.Background()), nil
}

// Status probes rclone, remotes and mount state.
func (m *Manager) Status(ctx context.Context) Status {
	m.mu.Lock()
	binary, remote, mountPath := m.rclone, m.remote, m.mountPath
	m.mu.Unlock()
	status := Status{
		Remote: remote, MountPath: mountPath, CheckedAt: m.now(),
		InstallHint: "brew install rclone macfuse   # macOS; Linux needs rclone + fuse3",
		RemoteHint:  "rclone config   # create a Google Drive remote named " + remote,
		FuseHint:    "macFUSE must be installed and allowed in System Settings",
	}
	if binary == "" {
		status.LastError = ErrRcloneMissing.Error()
		return status
	}
	status.RcloneInstalled = true
	if output, err := m.run(ctx, binary, "version"); err == nil {
		status.Version = firstLine(output)
	} else {
		status.LastError = trim(output, 500)
	}
	if output, err := m.run(ctx, binary, "listremotes"); err == nil {
		for _, line := range strings.Split(output, "\n") {
			name := strings.TrimSuffix(strings.TrimSpace(line), ":")
			if name != "" {
				status.Remotes = append(status.Remotes, name)
			}
		}
	}
	for _, name := range status.Remotes {
		if name == remote {
			status.RemoteConfigured = true
		}
	}
	status.Mounted = isMounted(mountPath)
	if !status.RemoteConfigured {
		status.LastError = ErrRemoteMissing.Error()
	}
	return status
}

// TestRemote verifies the remote is readable.
func (m *Manager) TestRemote(ctx context.Context) (Status, error) {
	status := m.Status(ctx)
	if !status.RcloneInstalled {
		return status, ErrRcloneMissing
	}
	if !status.RemoteConfigured {
		return status, ErrRemoteMissing
	}
	output, err := m.run(ctx, m.binary(), "lsd", status.Remote+":", "--max-depth", "1")
	if err != nil {
		status.LastError = trim(output, 800)
		return status, fmt.Errorf("%w: %v", ErrMountFailed, err)
	}
	status.LastError = ""
	return status, nil
}

// Mount starts an rclone mount and waits for the mountpoint to appear.
func (m *Manager) Mount(ctx context.Context) (Status, error) {
	status := m.Status(ctx)
	if !status.RcloneInstalled {
		return status, ErrRcloneMissing
	}
	if !status.RemoteConfigured {
		return status, ErrRemoteMissing
	}
	if status.Mounted {
		return status, nil
	}
	if err := os.MkdirAll(status.MountPath, 0o755); err != nil {
		return status, err
	}
	args := []string{
		"mount", status.Remote + ":", status.MountPath,
		"--vfs-cache-mode", "writes",
		"--dir-cache-time", "30s",
		"--daemon",
		"--log-file", filepath.Join(os.TempDir(), "cosharelab-rclone.log"),
	}
	output, err := m.runWithTimeout(ctx, 45*time.Second, m.binary(), args...)
	if err != nil {
		status.LastError = trim(output, 1000)
		return status, fmt.Errorf("%w: %s", ErrMountFailed, status.LastError)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if isMounted(status.MountPath) {
			status.Mounted = true
			status.LastError = ""
			return status, nil
		}
		select {
		case <-ctx.Done():
			return status, ErrMountFailed
		case <-time.After(500 * time.Millisecond):
		}
	}
	return status, fmt.Errorf("%w: mountpoint did not appear", ErrMountFailed)
}

// Unmount releases the mount.
func (m *Manager) Unmount(ctx context.Context) (Status, error) {
	status := m.Status(ctx)
	if !status.Mounted {
		return status, nil
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		var command *exec.Cmd
		if runtime.GOOS == "darwin" {
			command = exec.CommandContext(ctx, "umount", status.MountPath)
		} else if runtime.GOOS == "linux" {
			command = exec.CommandContext(ctx, "fusermount", "-u", status.MountPath)
		} else {
			return status, fmt.Errorf("gdrive: unmount unsupported on %s", runtime.GOOS)
		}
		if output, err := command.CombinedOutput(); err != nil {
			lastErr = fmt.Errorf("%s", trim(string(output), 800))
		} else {
			lastErr = nil
		}
		time.Sleep(500 * time.Millisecond)
		if !isMounted(status.MountPath) {
			status.Mounted = false
			status.LastError = ""
			return status, nil
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("mountpoint still mounted")
	}
	status.LastError = lastErr.Error()
	return status, fmt.Errorf("%w: %v", ErrMountFailed, lastErr)
}

func (m *Manager) binary() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rclone
}

func (m *Manager) run(ctx context.Context, binary string, args ...string) (string, error) {
	return m.runWithTimeout(ctx, m.timeout, binary, args...)
}

func (m *Manager) runWithTimeout(ctx context.Context, timeout time.Duration, binary string, args ...string) (string, error) {
	timeoutCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := exec.CommandContext(timeoutCtx, binary, args...)
	output, err := command.CombinedOutput()
	return string(output), err
}

func isMounted(path string) bool {
	binary, err := exec.LookPath("mount")
	if err != nil {
		return false
	}
	output, err := exec.Command(binary).CombinedOutput()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(output), "\n") {
		if strings.Contains(line, " on "+path+" ") || strings.HasSuffix(line, " on "+path) {
			return true
		}
	}
	return false
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	if absolute, err := filepath.Abs(path); err == nil {
		return absolute
	}
	return path
}

func firstLine(value string) string {
	value = strings.TrimSpace(value)
	if index := strings.IndexByte(value, '\n'); index >= 0 {
		return strings.TrimSpace(value[:index])
	}
	return value
}

func trim(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	return value[len(value)-limit:]
}
