package scheduler_test

import (
	"context"
	"math/rand"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/provider"
	"github.com/cosharelab/cosharelab/internal/scheduler"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func testProvider(t *testing.T, accounts []provider.AccountConfig, stock map[domain.GPUModel]int) provider.Adapter {
	t.Helper()
	adapter, err := provider.New("simulated", provider.Config{
		Accounts: accounts, Stock: stock, Clock: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	return adapter
}

func job(id string, gpu domain.GPUModel, qos domain.QOS) *domain.Job {
	return &domain.Job{
		ID: id, ProjectID: "proj_1", TemplateID: "video_super_resolution",
		SubmittedBy: "user_1", State: domain.StateQueued,
		CreatedAt: now.Add(-10 * time.Minute), QueueEnteredAt: now.Add(-5 * time.Minute),
		Resource:   domain.ResourcePolicy{GPUPreference: []domain.GPUModel{gpu}, MinVRAMGB: 24},
		Scheduling: domain.SchedulePolicy{QOS: qos},
		Execution:  domain.Execution{MaxRuntimeMinutes: 90},
		Estimate:   domain.CostEstimate{RuntimeMinutes: 18, WaitLowMinutes: 2, WaitHighMinutes: 8},
	}
}

func project() *domain.Project {
	return &domain.Project{ID: "proj_1", Name: "Studio"}
}

func TestPlanOrdersByPriorityAndExplains(t *testing.T) {
	engine := scheduler.New(scheduler.Config{
		Catalog: domain.DefaultCatalog(), Clock: func() time.Time { return now },
	})
	standard := job("job_standard", domain.GPUL4, domain.QOSStandard)
	urgent := job("job_urgent", domain.GPUL4, domain.QOSUrgent)
	urgent.CreatedAt = now.Add(-11 * time.Minute)

	plans := engine.Plan(scheduler.PlanRequest{
		Jobs:     []*domain.Job{standard, urgent},
		Projects: map[string]*domain.Project{"proj_1": project()},
		Stock:    map[domain.GPUModel]int{domain.GPUL4: 1},
		Now:      now,
	})
	if len(plans) != 2 {
		t.Fatalf("plans = %d", len(plans))
	}
	if plans[0].Job.ID != "job_urgent" {
		t.Fatalf("position 1 = %s, want urgent", plans[0].Job.ID)
	}
	if plans[0].Position != 1 || plans[1].Position != 2 {
		t.Fatalf("positions = %d %d", plans[0].Position, plans[1].Position)
	}
	if plans[1].Reason.Code != "high_priority_ahead" {
		t.Fatalf("second reason = %s", plans[1].Reason.Code)
	}
	if plans[1].Reason.ActionKey() == "" {
		t.Fatal("pending reason needs a next action key")
	}
	if plans[0].Rank.QOS <= plans[1].Rank.QOS {
		t.Fatalf("QOS score: %v vs %v", plans[0].Rank.QOS, plans[1].Rank.QOS)
	}
}

func TestPlanMarksOutOfStockAsIneligible(t *testing.T) {
	engine := scheduler.New(scheduler.Config{Clock: func() time.Time { return now }})
	plans := engine.Plan(scheduler.PlanRequest{
		Jobs:     []*domain.Job{job("job_1", domain.GPUL4, domain.QOSStandard)},
		Projects: map[string]*domain.Project{"proj_1": project()},
		Stock:    map[domain.GPUModel]int{domain.GPUL4: 0},
		Now:      now,
	})
	if plans[0].Eligible {
		t.Fatal("zero stock must not be eligible")
	}
	if plans[0].Reason.Code != domain.ReasonInventoryEmpty {
		t.Fatalf("reason = %s, want inventory", plans[0].Reason.Code)
	}
}

func TestPlanRespectsVramAndProjectWhitelist(t *testing.T) {
	engine := scheduler.New(scheduler.Config{Clock: func() time.Time { return now }})
	limited := &domain.Project{ID: "proj_1", AllowedGPUs: []domain.GPUModel{domain.GPUL4}}

	big := job("job_big", domain.GPUL4, domain.QOSStandard)
	big.Resource.MinVRAMGB = 40
	big.TemplateID = "video_generation"
	plans := engine.Plan(scheduler.PlanRequest{
		Jobs:     []*domain.Job{big},
		Projects: map[string]*domain.Project{"proj_1": limited},
		Stock:    map[domain.GPUModel]int{domain.GPUL4: 2},
		Now:      now,
	})
	if len(plans[0].Candidates) != 0 {
		t.Fatalf("candidates = %v, want none", plans[0].Candidates)
	}
	if plans[0].Reason.Code != domain.ReasonIneligible {
		t.Fatalf("reason = %s", plans[0].Reason.Code)
	}
}

func TestClaimCreatesFencedAttemptAndSession(t *testing.T) {
	adapter := testProvider(t,
		[]provider.AccountConfig{{ID: "acc_1", Credits: 10, Eligible: []domain.GPUModel{domain.GPUL4}}},
		map[domain.GPUModel]int{domain.GPUL4: 2})
	engine := scheduler.New(scheduler.Config{
		Provider: adapter, Clock: func() time.Time { return now },
	})
	result := engine.Claim(context.Background(), job("job_1", domain.GPUL4, domain.QOSStandard), project())
	if !result.OK() {
		t.Fatalf("claim failed: %v (class %s)", result.Error, result.Class)
	}
	if result.Attempt == nil || result.Session == nil {
		t.Fatal("claim must return attempt and session")
	}
	if result.Attempt.FencingToken == "" || result.Session.FencingToken != result.Attempt.FencingToken {
		t.Fatal("fencing token must be shared by attempt and session")
	}
	if result.Attempt.Number != 1 || result.Session.State != domain.SessionAssigned {
		t.Fatalf("attempt/session = %+v %+v", result.Attempt, result.Session)
	}
	if result.Ref().SessionID != result.Session.ID {
		t.Fatal("session ref must address the granted session")
	}
	inventory, _ := adapter.Inventory(context.Background())
	if inventory.Stock[domain.GPUL4] != 1 {
		t.Fatalf("stock = %d", inventory.Stock[domain.GPUL4])
	}
}

func TestClaimClassifiesConflictAndBalance(t *testing.T) {
	adapter := testProvider(t,
		[]provider.AccountConfig{{ID: "acc_1", Credits: 10, Eligible: []domain.GPUModel{domain.GPUL4}}},
		map[domain.GPUModel]int{domain.GPUL4: 2})
	engine := scheduler.New(scheduler.Config{Provider: adapter, Clock: func() time.Time { return now }})

	first := engine.Claim(context.Background(), job("job_1", domain.GPUL4, domain.QOSStandard), project())
	if !first.OK() {
		t.Fatal(first.Error)
	}
	second := engine.Claim(context.Background(), job("job_2", domain.GPUL4, domain.QOSStandard), project())
	if second.OK() || second.Class != provider.FailureConflict {
		t.Fatalf("class = %s, want conflict", second.Class)
	}
	if len(second.Rejections) == 0 {
		t.Fatal("refusal must be recorded")
	}

	broken := testProvider(t,
		[]provider.AccountConfig{{ID: "acc_1", Credits: 0, Eligible: []domain.GPUModel{domain.GPUL4}}},
		map[domain.GPUModel]int{domain.GPUL4: 1})
	engine = scheduler.New(scheduler.Config{Provider: broken, Clock: func() time.Time { return now }})
	result := engine.Claim(context.Background(), job("job_3", domain.GPUL4, domain.QOSStandard), project())
	if result.Class != provider.FailureBalance {
		t.Fatalf("class = %s, want balance", result.Class)
	}
}

func TestReleaseSessionStopsRemoteRuntime(t *testing.T) {
	adapter := testProvider(t,
		[]provider.AccountConfig{{ID: "acc_1", Credits: 10, Eligible: []domain.GPUModel{domain.GPUL4}}},
		map[domain.GPUModel]int{domain.GPUL4: 1})
	engine := scheduler.New(scheduler.Config{Provider: adapter, Clock: func() time.Time { return now }})
	result := engine.Claim(context.Background(), job("job_1", domain.GPUL4, domain.QOSStandard), project())
	if !result.OK() {
		t.Fatal(result.Error)
	}
	if err := engine.ReleaseSession(context.Background(), result.Session); err != nil {
		t.Fatalf("release: %v", err)
	}
	inventory, _ := adapter.Inventory(context.Background())
	if inventory.Stock[domain.GPUL4] != 1 {
		t.Fatalf("stock = %d, want released", inventory.Stock[domain.GPUL4])
	}
}

func TestBackoffSequenceAndJitter(t *testing.T) {
	want := []time.Duration{0, 15 * time.Second, 30 * time.Second, 60 * time.Second, 120 * time.Second}
	for step, expected := range want {
		if got := scheduler.Backoff(step, nil); got != expected {
			t.Fatalf("step %d = %v, want %v", step, got, expected)
		}
	}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 20; i++ {
		got := scheduler.Backoff(5, rng)
		if got < 96*time.Second || got > 144*time.Second {
			t.Fatalf("jittered backoff = %v", got)
		}
	}
}
