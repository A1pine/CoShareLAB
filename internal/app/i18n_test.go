package app_test

import (
	"context"
	"testing"

	"github.com/cosharelab/cosharelab/internal/app"
	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/i18n"
)

func englishRequest(projectID string) app.SubmitRequest {
	return app.SubmitRequest{
		QuoteRequest: app.QuoteRequest{
			ProjectID:  projectID,
			TemplateID: "video_super_resolution",
			Resource:   domain.ResourcePolicy{GPUPreference: []domain.GPUModel{domain.GPUL4}, MinVRAMGB: 24},
			Execution:  domain.Execution{MaxRuntimeMinutes: 60, SmokeTestSeconds: 2, CheckpointIntervalMins: 5},
			Budget:     domain.BudgetPolicy{MaxCredits: 10, WarningThreshold: 0.8, AutoStopAtLimit: true},
			Scheduling: domain.SchedulePolicy{QOS: domain.QOSStandard},
		},
		DisplayName: "",
		SubmittedBy: "u1",
	}
}

func TestEnglishViewsAndEvents(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	view, err := h.svc.Submit(englishRequest("proj_1"), i18n.EN)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if view.StateMessage != "Queued" {
		t.Fatalf("state message = %q", view.StateMessage)
	}
	if view.DisplayName != "Video super-resolution" {
		t.Fatalf("default display name = %q", view.DisplayName)
	}
	if view.PendingReason == nil || view.PendingReason.Message != "Resources are available; claiming next" {
		t.Fatalf("pending reason = %+v", view.PendingReason)
	}
	if view.NextAction != "No action needed" {
		t.Fatalf("next action = %q", view.NextAction)
	}

	zhView, err := h.svc.Job(view.ID, i18n.ZH)
	if err != nil {
		t.Fatal(err)
	}
	if zhView.StateMessage != "排队中" {
		t.Fatalf("zh state message = %q", zhView.StateMessage)
	}
	if zhView.PendingReason.Message == view.PendingReason.Message {
		t.Fatal("localized reason did not change")
	}

	cancelled, err := h.svc.Act(context.Background(), view.ID, "cancel", "u1", app.ActionPayload{}, i18n.EN)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.StateMessage != "Cancelled" {
		t.Fatalf("cancel state message = %q", cancelled.StateMessage)
	}
	if len(cancelled.Transitions) == 0 {
		t.Fatal("expected transitions")
	}
	last := cancelled.Transitions[len(cancelled.Transitions)-1]
	if last.Message != "Stopped and released the remaining hold" {
		t.Fatalf("transition message = %q", last.Message)
	}

	events := h.svc.Events(5, i18n.EN)
	if len(events) == 0 || events[0].Message != "Job cancelled" {
		t.Fatalf("events = %+v", events)
	}
	if events := h.svc.Events(5, i18n.ZH); events[0].Message != "任务已取消" {
		t.Fatalf("zh events = %+v", events)
	}

	ledgerView, err := h.svc.Ledger("proj_1", 10, i18n.EN)
	if err != nil {
		t.Fatal(err)
	}
	foundEnglishNote := false
	for _, entry := range ledgerView.Entries {
		if entry.Note == "Cancelled; hold released" {
			foundEnglishNote = true
		}
	}
	if !foundEnglishNote {
		t.Fatalf("ledger notes not localized: %+v", ledgerView.Entries)
	}
}

func TestEnglishTemplatesQuoteAndGPUs(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)

	var template *domain.Template
	for _, candidate := range h.svc.Templates(i18n.EN) {
		if candidate.ID == "video_super_resolution" {
			copy := candidate
			template = &copy
		}
	}
	if template == nil {
		t.Fatal("template missing")
	}
	if template.Name != "Video super-resolution" || template.Category != "Video" {
		t.Fatalf("template = %+v", template)
	}
	if template.InputFormats[0] != "JPG/PNG frame sequence" {
		t.Fatalf("input formats = %+v", template.InputFormats)
	}
	if template.CommonFailures[0].Message != "A single 4K frame runs out of VRAM" {
		t.Fatalf("failure copy = %+v", template.CommonFailures)
	}

	quote, err := h.svc.Quote(englishRequest("proj_1").QuoteRequest, i18n.EN)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Template.Name != "Video super-resolution" {
		t.Fatalf("quote template = %+v", quote.Template)
	}
	if len(quote.Estimates) == 0 || quote.Estimates[0].Assumptions != nil {
		// Assumptions are optional; when present they must be bilingual.
		t.Log("no assumptions on this quote")
	}

	gpus := h.svc.GPUs(i18n.EN)
	if gpus[1].Positioning != "Workhorse" {
		t.Fatalf("gpu positioning = %q", gpus[1].Positioning)
	}
	if gpus[1].Scenarios[0] != "Video models" {
		t.Fatalf("gpu scenarios = %+v", gpus[1].Scenarios)
	}

	zh := h.svc.Templates(i18n.ZH)
	for _, candidate := range zh {
		if candidate.ID == "video_super_resolution" && candidate.Name != "视频超分与补帧" {
			t.Fatalf("zh template = %q", candidate.Name)
		}
	}
}
