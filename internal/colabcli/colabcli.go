// Package colabcli bridges the official google-colab-cli. It detects the CLI
// and its authentication state, exposes the exact commands an operator must run
// and lets the control plane connect an already-authenticated identity.
package colabcli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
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
		cfg.AuthMode = "adc"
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

// run executes a command with a bounded timeout and returns combined output.
func (s *Service) run(ctx context.Context, binary string, args ...string) (string, error) {
	timeoutCtx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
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
