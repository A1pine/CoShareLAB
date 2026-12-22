package app_test

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/cosharelab/cosharelab/internal/app"
	"github.com/cosharelab/cosharelab/internal/domain"
)

func TestBudgetHardStopCannotBeDisabled(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	view := submit(t, h, func(req *app.SubmitRequest) {
		req.TemplateID = "custom_script"
		req.Resource = domain.ResourcePolicy{
			GPUPreference: []domain.GPUModel{domain.GPUL4}, MinVRAMGB: 16,
		}
		req.Execution.MaxRuntimeMinutes = 60
		req.Budget = domain.BudgetPolicy{MaxCredits: 0.01, WarningThreshold: 0.8, AutoStopAtLimit: false}
	})
	if !view.Budget.AutoStopAtLimit {
		t.Fatal("the hard budget fuse must not be switchable off")
	}
	for i := 0; i < 20; i++ {
		tick(t, h)
		current, err := h.svc.Job(view.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State == domain.StateSucceeded {
			t.Fatalf("job succeeded after exhausting its %v credit cap (spent %v)", view.Budget.MaxCredits, current.SpentCredits)
		}
		if current.State == domain.StateFailed {
			reason := current.Transitions[len(current.Transitions)-1].ReasonCode
			if reason != domain.ReasonBudgetHardStop {
				t.Fatalf("failed reason = %s, want %s", reason, domain.ReasonBudgetHardStop)
			}
			return
		}
	}
	t.Fatal("job did not stop at the budget cap")
}

func TestExpandGPURecomputesHold(t *testing.T) {
	h := newHarness(t, defaultAccounts(),
		map[domain.GPUModel]int{domain.GPUT4: 1, domain.GPUA100: 1}, 100)
	view := submit(t, h, func(req *app.SubmitRequest) {
		req.TemplateID = "custom_script"
		req.Resource = domain.ResourcePolicy{
			GPUPreference: []domain.GPUModel{domain.GPUT4}, MinVRAMGB: 8,
		}
		req.Execution.MaxRuntimeMinutes = 5
		req.Budget = domain.BudgetPolicy{MaxCredits: 100, WarningThreshold: 0.8, AutoStopAtLimit: true}
	})
	beforeHold := view.HoldCredits
	expanded, err := h.svc.Act(context.Background(), view.ID, "expand-gpu", "u1",
		app.ActionPayload{GPUs: []domain.GPUModel{domain.GPUA100}})
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	if expanded.HoldCredits <= beforeHold {
		t.Fatalf("hold did not grow with a costlier GPU: %v -> %v", beforeHold, expanded.HoldCredits)
	}
	if math.Abs(expanded.RequestedHold-expanded.HoldCredits) > 1e-9 {
		t.Fatalf("requested hold = %v, held = %v", expanded.RequestedHold, expanded.HoldCredits)
	}
	wallet, _ := h.svc.Wallet("proj_1")
	if math.Abs(wallet.Reserved-expanded.HoldCredits) > 1e-6 {
		t.Fatalf("wallet reserved = %v, job hold = %v", wallet.Reserved, expanded.HoldCredits)
	}

	runningHarness := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	running := advanceUntil(t, runningHarness, submit(t, runningHarness).ID, domain.StateRunning, 10)
	_, err = runningHarness.svc.Act(context.Background(), running.ID, "expand-gpu", "u1",
		app.ActionPayload{GPUs: []domain.GPUModel{domain.GPUA100}})
	var validation *app.ValidationError
	if !errors.As(err, &validation) || validation.Code != "expand_not_allowed" {
		t.Fatalf("expand while running = %v, want expand_not_allowed", err)
	}
}

func TestUrgentQOSRequiresProjectOwnerOrPlatformAdmin(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	request := func(actor string) app.SubmitRequest {
		return app.SubmitRequest{
			QuoteRequest: app.QuoteRequest{
				ProjectID:  "proj_1",
				TemplateID: "video_super_resolution",
				Resource: domain.ResourcePolicy{
					GPUPreference: []domain.GPUModel{domain.GPUL4}, MinVRAMGB: 24,
				},
				Execution:  domain.Execution{MaxRuntimeMinutes: 60, SmokeTestSeconds: 2, CheckpointIntervalMins: 5},
				Budget:     domain.BudgetPolicy{MaxCredits: 10, WarningThreshold: 0.8, AutoStopAtLimit: true},
				Scheduling: domain.SchedulePolicy{QOS: domain.QOSUrgent},
				Actor:      actor,
			},
			DisplayName: "Urgent job",
			SubmittedBy: actor,
		}
	}

	if _, err := h.svc.Quote(request("u2").QuoteRequest); !isValidation(err, "qos_approval_required") {
		t.Fatalf("non-owner quote = %v", err)
	}
	if _, err := h.svc.Submit(request("u2")); !isValidation(err, "qos_approval_required") {
		t.Fatalf("non-owner submit = %v", err)
	}
	if _, err := h.svc.Submit(request("u1")); err != nil {
		t.Fatalf("project owner submit: %v", err)
	}
	admin := request("u2")
	admin.PlatformAdmin = true
	if _, err := h.svc.Submit(admin); err != nil {
		t.Fatalf("platform admin submit: %v", err)
	}
}

func isValidation(err error, code string) bool {
	var validation *app.ValidationError
	return errors.As(err, &validation) && validation.Code == code
}
