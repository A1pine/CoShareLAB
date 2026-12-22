// Command cosharelabd starts the CoShareLAB control plane: accounts, the
// simulated Colab provider, the scheduling engine, the JSON/SSE API and the
// built web console. It seeds nothing except the four requested accounts and
// their personal workspaces.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cosharelab/cosharelab/internal/api"
	"github.com/cosharelab/cosharelab/internal/app"
	"github.com/cosharelab/cosharelab/internal/auth"
	"github.com/cosharelab/cosharelab/internal/colabauth"
	"github.com/cosharelab/cosharelab/internal/colabcli"
	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/gdrive"
	"github.com/cosharelab/cosharelab/internal/ledger"
	"github.com/cosharelab/cosharelab/internal/notebook"
	"github.com/cosharelab/cosharelab/internal/provider"
	"github.com/cosharelab/cosharelab/internal/proxy"
	"github.com/cosharelab/cosharelab/internal/scheduler"
	"github.com/cosharelab/cosharelab/internal/shared"
	"github.com/cosharelab/cosharelab/internal/store"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	staticDir := flag.String("static", "web/dist", "built console directory")
	tickEvery := flag.Duration("tick", 900*time.Millisecond, "real interval between scheduler ticks")
	step := flag.Duration("step", 30*time.Second, "simulated time advanced per tick")
	providerKind := flag.String("provider", "simulated", "provider adapter")
	accountsPath := flag.String("accounts", "var/accounts.json", "account database (salted hashes)")
	credentialsPath := flag.String("credentials", "var/bootstrap-credentials.txt", "one-time credential report for new accounts")
	registration := flag.Bool("registration", true, "enable invite-based self-registration")
	colabDev := flag.Bool("colab-dev", true, "allow clearly-labelled simulated Colab connections")
	colabSmokeScript := flag.String("colab-smoke-script", "scripts/mnist_t4_smoke.py", "fixed script for the real-GPU smoke test")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	accounts, credentials, err := auth.LoadOrCreate(*accountsPath, []auth.Spec{
		{Username: "admin", DisplayName: "Administrator", Role: auth.RoleAdmin},
		{Username: "lin", DisplayName: "Lin", Role: auth.RoleMember},
		{Username: "mei", DisplayName: "Mei", Role: auth.RoleMember},
		{Username: "ren", DisplayName: "Ren", Role: auth.RoleMember},
	}, auth.WithRegistration(*registration))
	if err != nil {
		logger.Error("accounts", "error", err)
		os.Exit(1)
	}
	if len(credentials) > 0 {
		if err := writeCredentials(*credentialsPath, credentials); err != nil {
			logger.Error("write credentials", "error", err)
			os.Exit(1)
		}
		for _, credential := range credentials {
			// Never write plaintext bootstrap passwords to logs: log collectors
			// usually retain and fan them out beyond the 0600 credential file.
			logger.Info("bootstrap account", "username", credential.Username,
				"role", credential.Role, "credentials", *credentialsPath)
		}
		logger.Info("bootstrap credentials written", "path", *credentialsPath)
	} else {
		logger.Info("accounts loaded", "path", *accountsPath, "users", len(accounts.ListUsers()))
	}

	repo, err := store.New("memory")
	if err != nil {
		logger.Error("repository", "error", err)
		os.Exit(1)
	}
	wallet := ledger.New()
	catalog := domain.DefaultCatalog()
	adapter, err := provider.New(*providerKind, provider.DefaultConfig())
	if err != nil {
		logger.Error("provider", "error", err)
		os.Exit(1)
	}
	engine := scheduler.New(scheduler.Config{Provider: adapter, Catalog: catalog, LeaseTTL: 45 * time.Second})
	svc := app.New(app.Config{
		Repo: repo, Ledger: wallet, Catalog: catalog, Engine: engine, Provider: adapter,
		Step: *step, DefaultActor: "scheduler",
	})

	for _, user := range accounts.ListUsers() {
		projectID := "proj_" + user.Username
		name := strings.TrimSpace(user.DisplayName)
		if name == "" {
			name = user.Username
		}
		if err := svc.EnsureWorkspace(projectID, name+" Workspace", user.Username, name); err != nil {
			logger.Error("workspace", "user", user.Username, "error", err)
			os.Exit(1)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	colabConfig := colabauth.Config{
		ClientID:     os.Getenv("COLAB_OAUTH_CLIENT_ID"),
		ClientSecret: os.Getenv("COLAB_OAUTH_CLIENT_SECRET"),
		RedirectURL:  os.Getenv("COLAB_OAUTH_REDIRECT_URL"),
		ConsoleURL:   os.Getenv("COLAB_CONSOLE_URL"),
		DevMode:      *colabDev,
	}
	if colabConfig.RedirectURL == "" {
		colabConfig.RedirectURL = defaultColabRedirect(*addr)
	}
	if colabConfig.ConsoleURL == "" {
		colabConfig.ConsoleURL = "http://localhost:5173/admin"
	}
	if scopes := os.Getenv("COLAB_OAUTH_SCOPES"); scopes != "" {
		for _, scope := range strings.Split(scopes, ",") {
			if trimmed := strings.TrimSpace(scope); trimmed != "" {
				colabConfig.Scopes = append(colabConfig.Scopes, trimmed)
			}
		}
	}
	colab := colabauth.New(colabConfig, adapter)
	cli := colabcli.New(colabcli.Config{
		Binary:      os.Getenv("COLAB_CLI_BIN"),
		Gcloud:      os.Getenv("COLAB_CLI_GCLOUD"),
		AuthMode:    os.Getenv("COLAB_CLI_AUTH"),
		OAuthConfig: os.Getenv("COLAB_CLI_OAUTH_CONFIG"),
	})
	proxyPool := proxy.New(proxy.Config{IPInfoURL: os.Getenv("PROXY_IPINFO_URL")})
	gdriveMount := gdrive.New(gdrive.Config{
		Rclone:    os.Getenv("RCLONE_BIN"),
		Remote:    os.Getenv("GDRIVE_REMOTE"),
		MountPath: os.Getenv("GDRIVE_MOUNT_PATH"),
	})
	sharedFolders := shared.New()
	notebooks := notebook.New(notebook.Config{
		Ledger: wallet, Catalog: catalog, Kernel: cli, Shared: sharedFolders, Clock: time.Now,
	})
	logger.Info("colab authentication", "oauth", colab.Configured(), "devMode", colab.DevMode(),
		"redirect", colab.RedirectURL())

	go func() {
		ticker := time.NewTicker(*tickEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				report, err := svc.Tick(ctx)
				if err != nil {
					logger.Error("tick", "error", err)
					continue
				}
				if report.Claimed+report.Completed+report.Failed+report.Expired > 0 {
					logger.Info("scheduler", "tick", report.Tick, "claimed", report.Claimed,
						"completed", report.Completed, "failed", report.Failed, "expired", report.Expired)
				}
			}
		}
	}()

	// Notebook kernels can block for minutes on remote CLI calls. Keep their
	// billing/stop sweep on its own ticker so it can never delay job claiming,
	// settlement or lease recovery.
	go func() {
		ticker := time.NewTicker(*tickEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				notebooks.Tick(ctx)
			}
		}
	}()

	server := &http.Server{
		Addr: *addr,
		Handler: api.New(api.Config{
			Service: svc, Auth: accounts, Colab: colab, CLI: cli, SmokeScript: *colabSmokeScript,
			Notebooks: notebooks, Shared: sharedFolders, GDrive: gdriveMount, Proxy: proxyPool,
			StaticDir: *staticDir, AllowedOrigin: os.Getenv("CORS_ALLOWED_ORIGIN"), Logger: logger,
		}).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	go func() {
		logger.Info("cosharelab listening", "addr", *addr, "console", *staticDir)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	notebooks.StopAll(context.Background())
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
	logger.Info("stopped")
}

// defaultColabRedirect builds a browser-reachable loopback callback for the
// configured listen address. Concatenating "http://127.0.0.1" with a host:port
// addr produced URLs such as http://127.0.0.1127.0.0.1:8080.
func defaultColabRedirect(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://127.0.0.1:8080/v1/admin/colab/callback"
	}
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/v1/admin/colab/callback"
}

func writeCredentials(path string, credentials []auth.Credential) error {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	var builder strings.Builder
	builder.WriteString("# CoShareLAB bootstrap credentials\n")
	builder.WriteString("# Generated once. Change the passwords after the first sign-in.\n")
	builder.WriteString(fmt.Sprintf("# %s\n\n", time.Now().Format(time.RFC3339)))
	builder.WriteString("role\tusername\tpassword\n")
	for _, credential := range credentials {
		builder.WriteString(fmt.Sprintf("%s\t%s\t%s\n", credential.Role, credential.Username, credential.Password))
	}
	return os.WriteFile(path, []byte(builder.String()), 0o600)
}
