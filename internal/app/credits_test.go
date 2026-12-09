package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/cosharelab/cosharelab/internal/app"
	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/ledger"
)

func TestCreditAllocationUsageAndWithdrawal(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 0)
	if err := h.svc.EnsureWorkspace("proj_lin", "Lin Workspace", "lin", "Lin"); err != nil {
		t.Fatalf("workspace: %v", err)
	}

	// Admin allocates 50 available credits to the user's personal workspace.
	wallet, err := h.svc.AdjustCredits("proj_lin", 50, "ledger.adjust.add")
	if err != nil {
		t.Fatalf("allocate: %v", err)
	}
	if wallet.Available != 150 || wallet.Granted != 150 {
		t.Fatalf("after allocation = %+v", wallet)
	}
	t.Logf("after allocation: granted=%.2f available=%.2f", wallet.Granted, wallet.Available)

	// The subaccount submits a real job against its personal workspace.
	view := submit(t, h, func(req *app.SubmitRequest) {
		req.ProjectID = "proj_lin"
		req.Budget.MaxCredits = 10
	})
	if view.HoldCredits <= 0 {
		t.Fatalf("hold = %v", view.HoldCredits)
	}
	beforeRun, _ := h.svc.Wallet("proj_lin")
	if beforeRun.Reserved != view.HoldCredits || beforeRun.Available+view.HoldCredits != 150 {
		t.Fatalf("reservation wallet = %+v", beforeRun)
	}
	t.Logf("after submit: reserved=%.2f available=%.2f", beforeRun.Reserved, beforeRun.Available)

	done := advanceUntil(t, h, view.ID, domain.StateSucceeded, 20)
	if done.SpentCredits <= 0 {
		t.Fatalf("job spent nothing: %+v", done)
	}
	afterRun, _ := h.svc.Wallet("proj_lin")
	if afterRun.Reserved != 0 {
		t.Fatalf("reserved not released: %+v", afterRun)
	}
	if got, want := afterRun.Available, 150-done.SpentCredits; abs(got-want) > 1e-6 {
		t.Fatalf("available = %v, want %v", got, want)
	}
	if afterRun.Spent != done.SpentCredits {
		t.Fatalf("spent = %v, job = %v", afterRun.Spent, done.SpentCredits)
	}
	t.Logf("after success: spent=%.2f available=%.2f reserved=%.2f", afterRun.Spent, afterRun.Available, afterRun.Reserved)
	if err := h.ledger.Reconcile(); err != nil {
		t.Fatalf("reconcile after run: %v", err)
	}

	// Admin withdraws from available credits.
	wallet, err = h.svc.AdjustCredits("proj_lin", -20, "ledger.adjust.remove")
	if err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	if got, want := wallet.Available, afterRun.Available-20; abs(got-want) > 1e-6 {
		t.Fatalf("after withdrawal available = %v, want %v", got, want)
	}
	if wallet.Spent != afterRun.Spent {
		t.Fatalf("withdrawal touched spent credits: %+v", wallet)
	}
	t.Logf("after admin withdrawal -20: granted=%.2f available=%.2f spent=%.2f", wallet.Granted, wallet.Available, wallet.Spent)
	if err := h.ledger.Reconcile(); err != nil {
		t.Fatalf("reconcile after withdrawal: %v", err)
	}

	// A second queued job reserves credits; admin can still only withdraw the
	// unallocated available part, never the reservation.
	second := submit(t, h, func(req *app.SubmitRequest) {
		req.ProjectID = "proj_lin"
		req.Budget.MaxCredits = 10
	})
	withHold, _ := h.svc.Wallet("proj_lin")
	if withHold.Reserved != second.HoldCredits || withHold.Reserved <= 0 {
		t.Fatalf("second hold = %+v", withHold)
	}
	wallet, err = h.svc.AdjustCredits("proj_lin", -10, "ledger.adjust.remove")
	if err != nil {
		t.Fatalf("withdraw with reservation: %v", err)
	}
	if wallet.Reserved != withHold.Reserved {
		t.Fatalf("withdrawal touched reserved credits: %+v", wallet)
	}
	if _, err := h.svc.AdjustCredits("proj_lin", -10000, "ledger.adjust.remove"); err == nil {
		t.Fatal("overdraw must fail")
	} else {
		var validation *app.ValidationError
		if !errors.As(err, &validation) || validation.Code != "credit_insufficient" {
			t.Fatalf("overdraw error = %v", err)
		}
	}

	// Ledger contains allocation, hold, capture, release and debit entries.
	kinds := map[ledger.Kind]bool{}
	for _, entry := range h.ledger.Entries("proj_lin", 0) {
		kinds[entry.Kind] = true
	}
	for _, kind := range []ledger.Kind{
		ledger.KindGrant, ledger.KindHold, ledger.KindCapture, ledger.KindRelease, ledger.KindDebit,
	} {
		if !kinds[kind] {
			t.Fatalf("ledger missing %s: %+v", kind, h.ledger.Entries("proj_lin", 0))
		}
	}
	if err := h.ledger.Reconcile(); err != nil {
		t.Fatalf("final reconcile: %v", err)
	}

	// Cancelling the second job releases its reservation in full.
	if _, err := h.svc.Act(context.Background(), second.ID, "cancel", "lin", app.ActionPayload{}); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	final, _ := h.svc.Wallet("proj_lin")
	if final.Reserved != 0 {
		t.Fatalf("cancel did not release reservation: %+v", final)
	}
	if err := h.ledger.Reconcile(); err != nil {
		t.Fatalf("reconcile after cancel: %v", err)
	}
}
