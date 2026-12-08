// Command cosharelabd starts the CoShareLAB control plane: the simulated
// Colab provider, the scheduling engine loop, the JSON/SSE API and the built
// web console.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cosharelab/cosharelab/internal/api"
	"github.com/cosharelab/cosharelab/internal/app"
	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/ledger"
	"github.com/cosharelab/cosharelab/internal/provider"
	"github.com/cosharelab/cosharelab/internal/scheduler"
	"github.com/cosharelab/cosharelab/internal/store"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	staticDir := flag.String("static", "web/dist", "built console directory")
	tickEvery := flag.Duration("tick", 900*time.Millisecond, "real interval between scheduler ticks")
	step := flag.Duration("step", 30*time.Second, "simulated time advanced per tick")
	providerKind := flag.String("provider", "simulated", "provider adapter")
	demo := flag.Bool("demo", true, "seed a demo project and jobs")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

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
	if *demo {
		seed(svc, logger)
		// Warm up so the console opens with a live run and a queued job.
		for i := 0; i < 6; i++ {
			if _, err := svc.Tick(context.Background()); err != nil {
				logger.Error("warm-up tick", "error", err)
				break
			}
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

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

	server := &http.Server{
		Addr:              *addr,
		Handler:           api.New(api.Config{Service: svc, StaticDir: *staticDir, Logger: logger}).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		logger.Info("cosharelab listening", "addr", *addr, "console", *staticDir)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
	logger.Info("stopped")
}

// seed creates one polished demo project and four jobs that exercise different
// service tiers, GPU classes and budgets.
func seed(svc *app.Service, logger *slog.Logger) {
	if len(svc.Projects()) > 0 {
		return
	}
	if err := svc.CreateProject(&domain.Project{
		ID: "proj_northlight", TenantID: "tenant_demo", Name: "Northlight Studio",
		OwnerID: "u_lin", Members: []domain.Member{
			{UserID: "u_lin", Name: "Lin", Role: domain.RoleOwner},
			{UserID: "u_mei", Name: "Mei", Role: domain.RoleAdmin},
			{UserID: "u_ren", Name: "Ren", Role: domain.RoleMember},
		},
		DailyCreditLimit: 120, ConcurrencyLimit: 3,
		AllowedGPUs: []domain.GPUModel{domain.GPUT4, domain.GPUL4, domain.GPUA100, domain.GPUG4},
		DefaultQOS:  domain.QOSStandard, RetentionDays: 14, CreatedAt: time.Now(),
	}); err != nil {
		logger.Warn("seed project", "error", err)
		return
	}
	if err := svc.Grant("proj_northlight", 240, "ledger.grant"); err != nil {
		logger.Warn("seed grant", "error", err)
		return
	}
	if err := svc.CreateProject(&domain.Project{
		ID: "proj_signal", TenantID: "tenant_demo", Name: "Signal Lab",
		OwnerID: "u_mei", Members: []domain.Member{
			{UserID: "u_mei", Name: "Mei", Role: domain.RoleOwner},
			{UserID: "u_lin", Name: "Lin", Role: domain.RoleMember},
		},
		DailyCreditLimit: 40, ConcurrencyLimit: 1,
		AllowedGPUs: []domain.GPUModel{domain.GPUT4, domain.GPUL4},
		DefaultQOS:  domain.QOSStandard, RetentionDays: 7, CreatedAt: time.Now(),
	}); err != nil {
		logger.Warn("seed second project", "error", err)
	}
	if err := svc.Grant("proj_signal", 120, "ledger.grant"); err != nil {
		logger.Warn("seed second grant", "error", err)
	}

	jobs := []app.SubmitRequest{
		{
			QuoteRequest: app.QuoteRequest{
				ProjectID: "proj_northlight", TemplateID: "video_super_resolution",
				Resource: domain.ResourcePolicy{
					GPUPreference: []domain.GPUModel{domain.GPUL4, domain.GPUA100, domain.GPUT4},
					MinVRAMGB:     24, AllowFallback: true, MaxWaitMinutes: 30,
				},
				Execution:  domain.Execution{MaxRuntimeMinutes: 60, SmokeTestSeconds: 2, CheckpointIntervalMins: 5},
				Budget:     domain.BudgetPolicy{MaxCredits: 8, WarningThreshold: 0.8, AutoStopAtLimit: true},
				Scheduling: domain.SchedulePolicy{QOS: domain.QOSStandard},
			},
			DisplayName: "Reel 04 · 4K restore", SubmittedBy: "u_lin",
		},
		{
			QuoteRequest: app.QuoteRequest{
				ProjectID: "proj_northlight", TemplateID: "whisper_batch",
				Resource: domain.ResourcePolicy{
					GPUPreference: []domain.GPUModel{domain.GPUT4}, MinVRAMGB: 16, AllowFallback: true,
				},
				Execution:  domain.Execution{MaxRuntimeMinutes: 28, SmokeTestSeconds: 2, CheckpointIntervalMins: 5},
				Budget:     domain.BudgetPolicy{MaxCredits: 3, WarningThreshold: 0.8, AutoStopAtLimit: true},
				Scheduling: domain.SchedulePolicy{QOS: domain.QOSInteractive},
			},
			DisplayName: "Interview set · subtitles", SubmittedBy: "u_mei",
		},
		{
			QuoteRequest: app.QuoteRequest{
				ProjectID: "proj_northlight", TemplateID: "blender_render",
				Resource: domain.ResourcePolicy{
					GPUPreference: []domain.GPUModel{domain.GPUL4, domain.GPUT4}, MinVRAMGB: 16, AllowFallback: true,
				},
				Execution:  domain.Execution{MaxRuntimeMinutes: 180, SmokeTestSeconds: 2, CheckpointIntervalMins: 10},
				Budget:     domain.BudgetPolicy{MaxCredits: 9, WarningThreshold: 0.8, AutoStopAtLimit: true},
				Scheduling: domain.SchedulePolicy{QOS: domain.QOSBatch},
			},
			DisplayName: "Product loop · frames 120–480", SubmittedBy: "u_ren",
		},
		{
			QuoteRequest: app.QuoteRequest{
				ProjectID: "proj_northlight", TemplateID: "comfyui_workflow",
				Resource: domain.ResourcePolicy{
					GPUPreference: []domain.GPUModel{domain.GPUL4, domain.GPUA100}, MinVRAMGB: 24,
					AllowFallback: false, AllowPreemption: true,
				},
				Execution:  domain.Execution{MaxRuntimeMinutes: 60, SmokeTestSeconds: 2, CheckpointIntervalMins: 5},
				Budget:     domain.BudgetPolicy{MaxCredits: 4, WarningThreshold: 0.8, AutoStopAtLimit: true},
				Scheduling: domain.SchedulePolicy{QOS: domain.QOSOpportunistic},
			},
			DisplayName: "Storyboard variations", SubmittedBy: "u_lin",
		},
	}
	for _, request := range jobs {
		if _, err := svc.Submit(request); err != nil {
			logger.Warn("seed job", "name", request.DisplayName, "error", err)
		}
	}
	if _, err := svc.Submit(app.SubmitRequest{
		QuoteRequest: app.QuoteRequest{
			ProjectID: "proj_signal", TemplateID: "whisper_batch",
			Resource: domain.ResourcePolicy{
				GPUPreference: []domain.GPUModel{domain.GPUT4}, MinVRAMGB: 16, AllowFallback: true,
			},
			Execution:  domain.Execution{MaxRuntimeMinutes: 25, SmokeTestSeconds: 2, CheckpointIntervalMins: 5},
			Budget:     domain.BudgetPolicy{MaxCredits: 2.5, WarningThreshold: 0.8, AutoStopAtLimit: true},
			Scheduling: domain.SchedulePolicy{QOS: domain.QOSInteractive},
		},
		DisplayName: "Podcast batch · 12 episodes", SubmittedBy: "u_mei",
	}); err != nil {
		logger.Warn("seed signal job", "error", err)
	}
	fmt.Println("seeded project proj_northlight with", len(jobs), "jobs")
}
