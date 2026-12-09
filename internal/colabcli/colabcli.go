// Package colabcli bridges the official google-colab-cli. It detects the CLI
// and its authentication state, exposes the exact commands an operator must run
// and lets the control plane connect an already-authenticated identity.
package colabcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const adcScopes = "openid,https://www.googleapis.com/auth/cloud-platform,https://www.googleapis.com/auth/userinfo.email,https://www.googleapis.com/auth/colaboratory"

// Config wires the CLI bridge.
type Config struct {
	Binary      string
	Gcloud      string
	AuthMode    string // adc | oauth2
	OAuthConfig string // optional --client-oauth-config
	Timeout     time.Duration
}

// Status is the admin-facing CLI state.
type Status struct {
	Installed      bool      `json:"installed"`
	Binary         string    `json:"binary"`
	Version        string    `json:"version,omitempty"`
	AuthMode       string    `json:"authMode"`
	OAuthConfig    string    `json:"oauthConfig,omitempty"`
	Authenticated  bool      `json:"authenticated"`
	Email          string    `json:"email,omitempty"`
	Usage          string    `json:"usage,omitempty"`
	Error          string    `json:"error,omitempty"`
	InstallCommand string    `json:"installCommand"`
	LoginCommand   string    `json:"loginCommand"`
	VerifyCommand  string    `json:"verifyCommand"`
	CheckedAt      time.Time `json:"checkedAt"`
}

// Service shells out to the official CLI.
type Service struct {
	cfg    Config
	binary string
	gcloud string
}

// New resolves the CLI paths. Missing binaries are reported by Status.
func New(cfg Config) *Service {
	if cfg.Binary == "" {
		cfg.Binary = "colab"
	}
	if cfg.Gcloud == "" {
		cfg.Gcloud = "gcloud"
	}
	if cfg.AuthMode == "" {
		cfg.AuthMode = "oauth2"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 20 * time.Second
	}
	binary, _ := exec.LookPath(cfg.Binary)
	gcloud, _ := exec.LookPath(cfg.Gcloud)
	return &Service{cfg: cfg, binary: binary, gcloud: gcloud}
}

// Status probes the CLI without exposing tokens.
func (s *Service) Status(ctx context.Context) Status {
	status := Status{
		AuthMode:       s.cfg.AuthMode,
		OAuthConfig:    s.cfg.OAuthConfig,
		InstallCommand: "uv tool install google-colab-cli",
		LoginCommand:   s.loginCommand(),
		VerifyCommand:  s.verifyCommand(),
		CheckedAt:      time.Now(),
		Binary:         s.cfg.Binary,
	}
	if s.binary == "" {
		status.Error = "google-colab-cli is not installed on the backend host"
		return status
	}
	status.Installed = true

	if output, err := s.run(ctx, s.binary, "version"); err == nil {
		status.Version = firstLine(output)
	} else if output, err := s.run(ctx, s.binary, "--version"); err == nil {
		status.Version = firstLine(output)
	}

	args := s.authArgs("usage")
	output, err := s.run(ctx, s.binary, args...)
	status.Usage = trimOutput(output, 4000)
	if err != nil {
		status.Error = trimOutput(output, 800)
		if status.Error == "" {
			status.Error = err.Error()
		}
		return status
	}
	status.Authenticated = true
	if strings.EqualFold(s.cfg.AuthMode, "adc") && s.gcloud != "" {
		listCtx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
		defer cancel()
		email, err := s.run(listCtx, s.gcloud, "auth", "list",
			"--filter=status:ACTIVE", "--format=value(account)")
		if err == nil {
			status.Email = firstLine(email)
		}
	}
	return status
}

var sessionNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{2,31}$`)

// StartSession creates a persistent Colab session for an interactive notebook.
func (s *Service) StartSession(ctx context.Context, gpu, name string) error {
	if !sessionNamePattern.MatchString(name) {
		return fmt.Errorf("colabcli: invalid session name")
	}
	switch strings.ToUpper(gpu) {
	case "T4", "L4", "G4", "A100", "H100":
	default:
		return fmt.Errorf("colabcli: unsupported GPU")
	}
	args := s.authArgs("new")
	args = append(args, "--gpu", strings.ToUpper(gpu), "--session", name)
	output, err := s.runWithTimeout(ctx, 8*time.Minute, s.binary, args...)
	if err != nil {
		return fmt.Errorf("colabcli: start session: %s", trimOutput(output, 1200))
	}
	return nil
}

// StopSession terminates a persistent session.
func (s *Service) StopSession(ctx context.Context, name string) error {
	if !sessionNamePattern.MatchString(name) {
		return fmt.Errorf("colabcli: invalid session name")
	}
	args := s.authArgs("stop")
	args = append(args, "--session", name)
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		output, err := s.runWithTimeout(ctx, 3*time.Minute, s.binary, args...)
		if err == nil {
			return nil
		}
		lastErr = fmt.Errorf("colabcli: stop session: %s", trimOutput(output, 800))
		select {
		case <-ctx.Done():
			return lastErr
		case <-time.After(time.Second):
		}
	}
	return lastErr
}

// ExecFile executes a local Python file inside an existing session.
func (s *Service) ExecFile(ctx context.Context, name, path string) (string, error) {
	if !sessionNamePattern.MatchString(name) {
		return "", fmt.Errorf("colabcli: invalid session name")
	}
	args := s.authArgs("exec")
	args = append(args, "--session", name, "--file", path, "--timeout", "600")
	output, err := s.runWithTimeout(ctx, 15*time.Minute, s.binary, args...)
	if err != nil {
		return trimOutput(output, 20000), fmt.Errorf("colabcli: exec: %s", trimOutput(output, 1200))
	}
	return trimOutput(output, 20000), nil
}

// UploadFile copies a local file into an existing session.
func (s *Service) UploadFile(ctx context.Context, name, localPath, remotePath string) error {
	if !sessionNamePattern.MatchString(name) {
		return fmt.Errorf("colabcli: invalid session name")
	}
	args := s.authArgs("upload")
	args = append(args, "--session", name, localPath, remotePath)
	output, err := s.runWithTimeout(ctx, 5*time.Minute, s.binary, args...)
	if err != nil {
		return fmt.Errorf("colabcli: upload: %s", trimOutput(output, 1200))
	}
	return nil
}

// SessionNameValid exposes the CLI-safe name rule.
func (s *Service) SessionNameValid(name string) bool { return sessionNamePattern.MatchString(name) }

// SmokeResult summarizes a real `colab run` execution.
type SmokeResult struct {
	Success         bool           `json:"success"`
	GPU             string         `json:"gpu"`
	Output          string         `json:"output"`
	Result          map[string]any `json:"result,omitempty"`
	DurationSeconds float64        `json:"durationSeconds"`
	UsageBefore     string         `json:"usageBefore,omitempty"`
	UsageAfter      string         `json:"usageAfter,omitempty"`
	Error           string         `json:"error,omitempty"`
}

// RunSmoke executes a fixed script on a fresh real Colab GPU. `colab run`
// releases the VM automatically unless the process is killed externally.
func (s *Service) RunSmoke(ctx context.Context, gpu, script string) SmokeResult {
	result := SmokeResult{GPU: gpu}
	if s.binary == "" {
		result.Error = "google-colab-cli is not installed"
		return result
	}
	switch strings.ToUpper(gpu) {
	case "T4", "L4", "G4", "A100", "H100":
	default:
		result.Error = "unsupported GPU"
		return result
	}
	if _, err := os.Stat(script); err != nil {
		result.Error = "smoke script not found: " + script
		return result
	}

	usageCtx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	result.UsageBefore, _ = s.run(usageCtx, s.binary, s.authArgs("usage")...)
	cancel()

	args := []string{"--auth", s.cfg.AuthMode}
	if s.cfg.OAuthConfig != "" {
		args = append(args, "--client-oauth-config", s.cfg.OAuthConfig)
	}
	// Docs: --timeout is "seconds to wait without output", not total runtime.
	// The script emits progress before download, training and evaluation.
	args = append(args, "run", "--gpu", strings.ToUpper(gpu), "--timeout", "300", script)

	started := time.Now()
	output, err := s.runWithTimeout(ctx, 20*time.Minute, s.binary, args...)
	result.DurationSeconds = time.Since(started).Seconds()
	result.Output = trimOutput(output, 20000)
	if err != nil {
		result.Error = err.Error()
		if result.Output == "" {
			result.Output = result.Error
		}
		return result
	}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "COSHARE_RESULT ") {
			continue
		}
		var parsed map[string]any
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "COSHARE_RESULT ")), &parsed) == nil {
			result.Result = parsed
		}
	}
	result.Success = true

	usageAfterCtx, afterCancel := context.WithTimeout(ctx, s.cfg.Timeout)
	result.UsageAfter, _ = s.run(usageAfterCtx, s.binary, s.authArgs("usage")...)
	afterCancel()
	return result
}

// Email returns the authenticated identity, if discoverable.
func (s *Service) Email(ctx context.Context) (string, error) {
	status := s.Status(ctx)
	if !status.Authenticated {
		return "", fmt.Errorf("colab cli is not authenticated")
	}
	return status.Email, nil
}

func (s *Service) authArgs(command string) []string {
	args := []string{"--auth", s.cfg.AuthMode}
	if s.cfg.OAuthConfig != "" {
		args = append(args, "--client-oauth-config", s.cfg.OAuthConfig)
	}
	return append(args, command)
}

func (s *Service) loginCommand() string {
	if strings.EqualFold(s.cfg.AuthMode, "adc") {
		return "gcloud auth application-default login \\\n  --scopes=" + adcScopes
	}
	base := "colab --auth oauth2"
	if s.cfg.OAuthConfig != "" {
		base += " --client-oauth-config " + s.cfg.OAuthConfig
	}
	return base + " usage"
}

func (s *Service) verifyCommand() string {
	base := "colab --auth " + s.cfg.AuthMode
	if s.cfg.OAuthConfig != "" {
		base += " --client-oauth-config " + s.cfg.OAuthConfig
	}
	return base + " usage"
}

// run executes a command with the configured probe timeout.
func (s *Service) run(ctx context.Context, binary string, args ...string) (string, error) {
	return s.runWithTimeout(ctx, s.cfg.Timeout, binary, args...)
}

// runWithTimeout executes a command with an explicit timeout.
func (s *Service) runWithTimeout(ctx context.Context, timeout time.Duration, binary string, args ...string) (string, error) {
	timeoutCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := exec.CommandContext(timeoutCtx, binary, args...)
	command.Env = append(os.Environ(), "NO_COLOR=1", "TERM=dumb")
	var buffer bytes.Buffer
	command.Stdout = &buffer
	command.Stderr = &buffer
	err := command.Run()
	return buffer.String(), err
}

func firstLine(value string) string {
	value = strings.TrimSpace(value)
	if index := strings.IndexByte(value, '\n'); index >= 0 {
		return strings.TrimSpace(value[:index])
	}
	return value
}

func trimOutput(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	return value[len(value)-limit:]
}
