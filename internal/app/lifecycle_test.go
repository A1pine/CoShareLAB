package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/app"
	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/ledger"
	"github.com/cosharelab/cosharelab/internal/provider"
	"github.com/cosharelab/cosharelab/internal/scheduler"
	"github.com/cosharelab/cosharelab/internal/store"
)

type harness struct {
	svc      *app.Service
	provider provider.Adapter
	ledger   *ledger.Service
	repo     store.Repository
	now      *time.Time
}

func newHarness(t *testing.T, accounts []provider.AccountConfig, stock map[domain.GPUModel]int, grant float64) *harness {
	t.Helper()
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	repo := store.NewMemory()
	wallet := ledger.New()
	catalog := domain.DefaultCatalog()
	adapter, err := provider.New("simulated", provider.Config{
		Accounts: accounts, Stock: stock, Clock: clock, LeaseTTL: 45 * time.Second,
	})
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	engine := scheduler.New(scheduler.Config{Provider: adapter, Clock: clock, BackfillGap: 8 * time.Minute})
	svc := app.New(app.Config{
		Repo: repo, Ledger: wallet, Catalog: catalog, Engine: engine, Provider: adapter,
		Clock: clock, Step: 6 * time.Minute, DefaultActor: "scheduler",
	})
	if err := svc.CreateProject(&domain.Project{
		ID: "proj_1", Name: "Studio", OwnerID: "u1", DefaultQOS: domain.QOSStandard,
		ConcurrencyLimit: 2, DailyCreditLimit: 500,
	}); err != nil {
		t.Fatalf("project: %v", err)
	}
	if grant > 0 {
		if err := svc.Grant("proj_1", grant, "seed"); err != nil {
			t.Fatalf("grant: %v", err)
		}
	}
	return &harness{svc: svc, provider: adapter, ledger: wallet, repo: repo, now: &now}
}

func defaultAccounts() []provider.AccountConfig {
	return []provider.AccountConfig{{
		ID: "acc_1", Label: "Pool", Region: "asia", Credits: 100,
		Eligible: []domain.GPUModel{domain.GPUT4, domain.GPUL4, domain.GPUA100, domain.GPUG4},
	}}
}

func submit(t *testing.T, h *harness, options ...func(*app.SubmitRequest)) *app.JobView {
	t.Helper()
	req := app.SubmitRequest{
		QuoteRequest: app.QuoteRequest{
			ProjectID:  "proj_1",
			TemplateID: "video_super_resolution",
			Resource: domain.ResourcePolicy{
				GPUPreference: []domain.GPUModel{domain.GPUL4}, MinVRAMGB: 24,
			},
			Execution:  domain.Execution{MaxRuntimeMinutes: 60, SmokeTestSeconds: 2, CheckpointIntervalMins: 5},
			Budget:     domain.BudgetPolicy{MaxCredits: 10, WarningThreshold: 0.8, AutoStopAtLimit: true},
			Scheduling: domain.SchedulePolicy{QOS: domain.QOSStandard},
		},
		DisplayName: "Test job",
		SubmittedBy: "u1",
	}
	for _, option := range options {
		option(&req)
	}
	view, err := h.svc.Submit(req)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	return view
}

func tick(t *testing.T, h *harness) app.TickReport {
	t.Helper()
	report, err := h.svc.Tick(context.Background())
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	return report
}

func advanceUntil(t *testing.T, h *harness, jobID string, target domain.State, maxTicks int) *app.JobView {
	t.Helper()
	for i := 0; i < maxTicks; i++ {
		tick(t, h)
		view, err := h.svc.Job(jobID)
		if err != nil {
			t.Fatalf("job view: %v", err)
		}
		if view.State == target {
			return view
		}
		if view.State.Terminal() && view.State != target {
			reason := ""
			if len(view.Transitions) > 0 {
				reason = view.Transitions[len(view.Transitions)-1].ReasonCode
			}
			t.Fatalf("job reached %s while waiting for %s (reason: %s)", view.State, target, reason)
		}
	}
	view, _ := h.svc.Job(jobID)
	t.Fatalf("job still %s after %d ticks, want %s", view.State, maxTicks, target)
	return nil
}

func TestSubmitHoldsBudgetAndQueues(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	view := submit(t, h)

	if view.State != domain.StateQueued {
		t.Fatalf("state = %s, want QUEUED", view.State)
	}
	if view.HoldCredits <= 0 || view.Wallet.Reserved != view.HoldCredits {
		t.Fatalf("hold = %v wallet = %+v", view.HoldCredits, view.Wallet)
	}
	if view.QueuePosition != 1 {
		t.Fatalf("position = %d", view.QueuePosition)
	}
	if view.PendingReason == nil || view.PendingReason.Code == "" {
		t.Fatal("queued job must explain its pending reason")
	}
	if err := h.ledger.Reconcile(); err != nil {
		t.Fatalf("ledger: %v", err)
	}

	quote, err := h.svc.Quote(app.QuoteRequest{
		ProjectID: "proj_1", TemplateID: "video_super_resolution",
		Resource:   domain.ResourcePolicy{GPUPreference: []domain.GPUModel{domain.GPUL4}, MinVRAMGB: 24, AllowFallback: true},
		Execution:  domain.Execution{MaxRuntimeMinutes: 60},
		Budget:     domain.BudgetPolicy{MaxCredits: 10},
		Scheduling: domain.SchedulePolicy{QOS: domain.QOSStandard},
	})
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	if quote.Recommended == nil || quote.Recommended.GPU != domain.GPUL4 {
		t.Fatalf("recommended = %+v", quote.Recommended)
	}
	if len(quote.Estimates) < 2 {
		t.Fatalf("fallback estimates missing: %+v", quote.Estimates)
	}
}

func TestFullLifecycleRunsToSettlement(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	view := submit(t, h)

	done := advanceUntil(t, h, view.ID, domain.StateSucceeded, 20)
	if done.SpentCredits <= 0 {
		t.Fatalf("spent = %v", done.SpentCredits)
	}
	if done.HoldCredits != 0 {
		t.Fatalf("hold not released: %v", done.HoldCredits)
	}
	if done.Progress != 1 {
		t.Fatalf("progress = %v", done.Progress)
	}
	if done.Wallet.Available <= 0 || done.Wallet.Reserved != 0 {
		t.Fatalf("wallet = %+v", done.Wallet)
	}
	if done.Estimate.TotalCredits <= 0 {
		t.Fatal("estimate missing")
	}
	if len(done.Attempts) != 1 || done.Attempts[0].State != domain.AttemptSucceeded {
		t.Fatalf("attempts = %+v", done.Attempts)
	}
	if done.Session != nil {
		t.Fatal("session must be released after success")
	}
	if err := h.ledger.Reconcile(); err != nil {
		t.Fatalf("ledger: %v", err)
	}
	// Critical rule: no charge while queued; available = grant - spent.
	if got, want := done.Wallet.Available, 100-done.SpentCredits; abs(got-want) > 1e-6 {
		t.Fatalf("available = %v, want %v", got, want)
	}
}

func TestClaimSkipsOutOfStockCandidate(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 0, domain.GPUA100: 1}, 100)
	view := submit(t, h, func(req *app.SubmitRequest) {
		req.Resource.GPUPreference = []domain.GPUModel{domain.GPUL4, domain.GPUA100}
	})
	done := advanceUntil(t, h, view.ID, domain.StateSucceeded, 20)
	if done.Attempts[0].GPU != domain.GPUA100 {
		t.Fatalf("gpu = %s, want A100", done.Attempts[0].GPU)
	}
}

func TestAccountConflictIsClassifiedAndRetried(t *testing.T) {
	h := newHarness(t, []provider.AccountConfig{{
		ID: "acc_1", Credits: 100, Eligible: []domain.GPUModel{domain.GPUL4},
	}}, map[domain.GPUModel]int{domain.GPUL4: 2}, 100)
	first := submit(t, h)
	*h.now = h.now.Add(time.Second)
	second := submit(t, h)

	tick(t, h) // claims first
	view, err := h.svc.Job(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.State != domain.StateQueued {
		t.Fatalf("second state = %s", view.State)
	}
	if view.Claim.LastReasonCode != domain.ReasonAccountConflict {
		t.Fatalf("reason = %s, want account conflict", view.Claim.LastReasonCode)
	}
	if view.Claim.NextRetryAt == nil {
		t.Fatal("conflict must schedule a retry")
	}
	if view.PendingReason == nil || view.PendingReason.Code != domain.ReasonAccountConflict {
		t.Fatalf("pending reason = %+v", view.PendingReason)
	}
	_ = first
	_ = second
}

func TestInsufficientBudgetWaitsThenResumes(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 0)
	// Grant less than the requested hold after project creation.
	if err := h.svc.Grant("proj_1", 1, "small"); err != nil {
		t.Fatal(err)
	}
	view := submit(t, h, func(req *app.SubmitRequest) {
		req.Budget.MaxCredits = 5
	})
	if view.State != domain.StateWaitingBudget {
		t.Fatalf("state = %s, want WAITING_BUDGET", view.State)
	}
	if view.HoldCredits != 0 || view.Wallet.Reserved != 0 {
		t.Fatalf("no hold expected: %+v", view)
	}
	if err := h.svc.Grant("proj_1", 50, "topup"); err != nil {
		t.Fatal(err)
	}
	tick(t, h)
	queued, err := h.svc.Job(view.ID)
	if err != nil {
		t.Fatal(err)
	}
	if queued.State == domain.StateWaitingBudget {
		t.Fatalf("job did not resume after top-up: %+v", queued.Claim)
	}
	if queued.HoldCredits <= 0 {
		t.Fatalf("hold = %v after top-up", queued.HoldCredits)
	}
}

func TestCancelRefundsUnusedHold(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	view := submit(t, h)
	advanceUntil(t, h, view.ID, domain.StateRunning, 10)
	tick(t, h) // accrue at least one simulated billing step

	cancelled, err := h.svc.Act(context.Background(), view.ID, "cancel", "u1", app.ActionPayload{})
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if cancelled.State != domain.StateCancelled {
		t.Fatalf("state = %s", cancelled.State)
	}
	if cancelled.HoldCredits != 0 || cancelled.Wallet.Reserved != 0 {
		t.Fatalf("hold not released: %+v", cancelled)
	}
	if cancelled.SpentCredits <= 0 {
		t.Fatal("cancelling a running job must charge actual usage")
	}
	if cancelled.Session != nil {
		t.Fatal("session must be stopped")
	}
	if err := h.ledger.Reconcile(); err != nil {
		t.Fatalf("ledger: %v", err)
	}
	inventory, _ := h.provider.Inventory(context.Background())
	if inventory.Stock[domain.GPUL4] != 1 {
		t.Fatalf("stock = %d, gpu not released", inventory.Stock[domain.GPUL4])
	}
}

func TestRetryAfterSuccessRequeues(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	view := submit(t, h)
	advanceUntil(t, h, view.ID, domain.StateSucceeded, 20)

	retried, err := h.svc.Act(context.Background(), view.ID, "retry", "u1", app.ActionPayload{})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if retried.State != domain.StateQueued {
		t.Fatalf("state = %s", retried.State)
	}
	if retried.CompletedAt != nil {
		t.Fatal("retry must clear completion time")
	}
	if retried.HoldCredits <= 0 {
		t.Fatalf("retry must reserve again, hold = %v", retried.HoldCredits)
	}
	if retried.Progress != 0 {
		t.Fatalf("progress = %v", retried.Progress)
	}
}

func TestPreemptReleasesGPUAndCheckpoints(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	view := submit(t, h, func(req *app.SubmitRequest) {
		req.Resource.AllowPreemption = true
	})
	advanceUntil(t, h, view.ID, domain.StateRunning, 10)

	preempted, err := h.svc.Act(context.Background(), view.ID, "preempt", "admin", app.ActionPayload{})
	if err != nil {
		t.Fatalf("preempt: %v", err)
	}
	if preempted.State != domain.StateQueued {
		t.Fatalf("state = %s", preempted.State)
	}
	if preempted.CheckpointAt == nil {
		t.Fatal("preemption must record a checkpoint")
	}
	if preempted.Attempts[0].State != domain.AttemptPreempted {
		t.Fatalf("attempt = %s", preempted.Attempts[0].State)
	}
	inventory, _ := h.provider.Inventory(context.Background())
	if inventory.Stock[domain.GPUL4] != 1 {
		t.Fatalf("stock = %d", inventory.Stock[domain.GPUL4])
	}
}

func TestLeaseExpiryReleasesStock(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	view := submit(t, h)
	tick(t, h) // claim only; confirmation comes on the next tick
	offered, _ := h.svc.Job(view.ID)
	if offered.State != domain.StateOffered {
		t.Fatalf("state = %s, want OFFERED", offered.State)
	}
	*h.now = h.now.Add(50 * time.Second)
	report := tick(t, h)
	if report.Expired == 0 {
		t.Fatal("expiry must be reported")
	}
	after, _ := h.svc.Job(view.ID)
	if after.State != domain.StateQueued {
		t.Fatalf("state = %s", after.State)
	}
	if after.Claim.LastReasonCode != domain.ReasonLeaseExpired {
		t.Fatalf("reason = %s", after.Claim.LastReasonCode)
	}
	inventory, _ := h.provider.Inventory(context.Background())
	if inventory.Stock[domain.GPUL4] != 1 {
		t.Fatalf("stock = %d, lease did not release", inventory.Stock[domain.GPUL4])
	}
}

func TestBudgetFuseStopsRun(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	view := submit(t, h, func(req *app.SubmitRequest) {
		req.Budget.MaxCredits = 0.5
	})
	done := advanceUntil(t, h, view.ID, domain.StateFailed, 12)
	found := false
	for _, transition := range done.Transitions {
		if transition.ReasonCode == domain.ReasonBudgetHardStop {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected budget hard stop, transitions: %+v", done.Transitions)
	}
	if done.SpentCredits > 0.5+1e-6 {
		t.Fatalf("spent %.3f exceeds cap", done.SpentCredits)
	}
	if done.Wallet.Reserved != 0 {
		t.Fatalf("reserved = %v", done.Wallet.Reserved)
	}
}

func TestProjectConcurrencyLimit(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 2}, 100)
	if err := h.svc.CreateProject(&domain.Project{
		ID: "proj_tight", Name: "Tight", DefaultQOS: domain.QOSStandard,
		ConcurrencyLimit: 1, AllowedGPUs: []domain.GPUModel{domain.GPUL4},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Grant("proj_tight", 100, "seed"); err != nil {
		t.Fatal(err)
	}
	one := submit(t, h, func(req *app.SubmitRequest) { req.ProjectID = "proj_tight" })
	*h.now = h.now.Add(time.Second)
	two := submit(t, h, func(req *app.SubmitRequest) { req.ProjectID = "proj_tight" })

	tick(t, h)
	first, _ := h.svc.Job(one.ID)
	second, _ := h.svc.Job(two.ID)
	if first.State != domain.StateOffered {
		t.Fatalf("first = %s, want OFFERED", first.State)
	}
	if second.State != domain.StateQueued {
		t.Fatalf("second = %s, want QUEUED", second.State)
	}
	if second.Claim.LastReasonCode != "concurrency_limit" {
		t.Fatalf("reason = %s", second.Claim.LastReasonCode)
	}
}

func TestCancelBeforeClaimRefundsEverything(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	view := submit(t, h)
	cancelled, err := h.svc.Act(context.Background(), view.ID, "cancel", "u1", app.ActionPayload{})
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.SpentCredits != 0 {
		t.Fatalf("spent = %v", cancelled.SpentCredits)
	}
	wallet, _ := h.svc.Wallet("proj_1")
	if wallet.Available != 100 {
		t.Fatalf("available = %v, want full refund", wallet.Available)
	}
}

func TestValidationRejectsBadRequests(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	cases := []struct {
		name   string
		mutate func(*app.SubmitRequest)
	}{
		{"missing project", func(r *app.SubmitRequest) { r.ProjectID = "nope" }},
		{"unknown template", func(r *app.SubmitRequest) { r.TemplateID = "nope" }},
		{"zero budget", func(r *app.SubmitRequest) { r.Budget.MaxCredits = 0 }},
		{"runtime above qos", func(r *app.SubmitRequest) { r.Execution.MaxRuntimeMinutes = 400 }},
		{"past deadline", func(r *app.SubmitRequest) {
			past := h.now.Add(-time.Hour)
			r.Scheduling.Deadline = &past
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := app.SubmitRequest{
				QuoteRequest: app.QuoteRequest{
					ProjectID: "proj_1", TemplateID: "video_super_resolution",
					Resource:   domain.ResourcePolicy{GPUPreference: []domain.GPUModel{domain.GPUL4}},
					Execution:  domain.Execution{MaxRuntimeMinutes: 60},
					Budget:     domain.BudgetPolicy{MaxCredits: 10},
					Scheduling: domain.SchedulePolicy{QOS: domain.QOSStandard},
				},
				SubmittedBy: "u1",
			}
			tc.mutate(&req)
			if _, err := h.svc.Submit(req); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestUnknownActionAndJob(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	if _, err := h.svc.Act(context.Background(), "missing", "cancel", "u1", app.ActionPayload{}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	view := submit(t, h)
	if _, err := h.svc.Act(context.Background(), view.ID, "explode", "u1", app.ActionPayload{}); err == nil {
		t.Fatal("unknown action must fail")
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func TestEventsArePublishedToLiveSubscribers(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	channel, cancel := h.svc.SubscribeEvents()
	defer cancel()

	submit(t, h)

	select {
	case event := <-channel:
		if event.Type != domain.EventJobCreated && event.Type != domain.EventJobQueued {
			t.Fatalf("event type = %s", event.Type)
		}
		if event.JobID == "" {
			t.Fatal("event must carry the job id")
		}
	case <-time.After(time.Second):
		t.Fatal("subscriber received no event")
	}
}

func TestDailyProjectLimitRejectsSubmission(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	if err := h.svc.CreateProject(&domain.Project{
		ID: "proj_daily", Name: "Daily", DailyCreditLimit: 1,
		ConcurrencyLimit: 2, DefaultQOS: domain.QOSStandard,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Grant("proj_daily", 100, "seed"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ledger.Hold("proj_daily", "job_history", 1, "test", *h.now); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ledger.Capture("proj_daily", "job_history", 1, "test", *h.now); err != nil {
		t.Fatal(err)
	}

	_, err := h.svc.Submit(englishRequest("proj_daily"))
	var validation *app.ValidationError
	if !errors.As(err, &validation) || validation.Code != "daily_limit_reached" {
		t.Fatalf("err = %v, want daily_limit_reached", err)
	}
}

func TestOrphanSessionIsReaped(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	orphan := &domain.Session{
		ID: "ses_orphan", AccountID: "acc_1", JobID: "job_missing", AttemptID: "att_x",
		GPU: domain.GPUL4, FencingToken: "fen_x", State: domain.SessionAssigned,
		LeaseExpiresAt: h.now.Add(time.Minute), CreatedAt: *h.now,
	}
	if err := h.repo.SaveSession(orphan); err != nil {
		t.Fatal(err)
	}
	tick(t, h)
	if sessions := h.repo.Sessions(); len(sessions) != 0 {
		t.Fatalf("orphan survived: %+v", sessions)
	}
}

func TestEnsureWorkspaceIsIdempotent(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 0)
	if err := h.svc.EnsureWorkspace("proj_lin", "Lin Workspace", "lin", "Lin"); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	project, ok := h.repo.Project("proj_lin")
	if !ok || project.OwnerID != "lin" {
		t.Fatalf("project = %+v", project)
	}
	wallet, _ := h.svc.Wallet("proj_lin")
	if wallet.Available != 100 || wallet.Granted != 100 {
		t.Fatalf("wallet = %+v", wallet)
	}
	if err := h.svc.EnsureWorkspace("proj_lin", "Lin Workspace", "lin", "Lin"); err != nil {
		t.Fatal(err)
	}
	wallet, _ = h.svc.Wallet("proj_lin")
	if wallet.Granted != 100 {
		t.Fatalf("workspace must not grant twice: %+v", wallet)
	}
}
