package ledger_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/ledger"
)

var t0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

func TestWalletLifecycleKeepsInvariant(t *testing.T) {
	svc := ledger.New()
	if _, err := svc.Grant("proj_1", 100, "seed", t0); err != nil {
		t.Fatalf("grant: %v", err)
	}
	if _, err := svc.Hold("proj_1", "job_1", 10, "reserve", t0.Add(time.Minute)); err != nil {
		t.Fatalf("hold: %v", err)
	}
	if _, err := svc.Capture("proj_1", "job_1", 4, "run", t0.Add(2*time.Minute)); err != nil {
		t.Fatalf("capture: %v", err)
	}
	if _, err := svc.Release("proj_1", "job_1", 6, "unused", t0.Add(3*time.Minute)); err != nil {
		t.Fatalf("release: %v", err)
	}

	wallet, ok := svc.Wallet("proj_1")
	if !ok {
		t.Fatal("wallet missing")
	}
	if wallet.Granted != 100 || wallet.Available != 96 || wallet.Reserved != 0 || wallet.Spent != 4 {
		t.Fatalf("unexpected wallet: %+v", wallet)
	}
	if err := svc.Reconcile(); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	entries := svc.Entries("proj_1", 0)
	if len(entries) != 4 {
		t.Fatalf("entries = %d, want 4", len(entries))
	}
	if entries[0].Kind != ledger.KindRelease {
		t.Fatalf("newest entry = %s, want RELEASE", entries[0].Kind)
	}
	if entries[0].Spent != 4 || entries[0].Available != 96 {
		t.Fatalf("snapshot balances wrong: %+v", entries[0])
	}
}

func TestHoldRejectsOverspend(t *testing.T) {
	svc := ledger.New()
	if _, err := svc.Grant("proj_1", 5, "", t0); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Hold("proj_1", "job_1", 6, "", t0)
	if !errors.Is(err, ledger.ErrInsufficientCredits) {
		t.Fatalf("err = %v, want ErrInsufficientCredits", err)
	}
	wallet, _ := svc.Wallet("proj_1")
	if wallet.Available != 5 || wallet.Reserved != 0 {
		t.Fatalf("failed hold mutated wallet: %+v", wallet)
	}
	if svc.ReservedForJob("job_1") != 0 {
		t.Fatal("failed hold must not reserve")
	}
}

func TestCaptureAndReleaseCannotExceedReserved(t *testing.T) {
	svc := ledger.New()
	_, _ = svc.Grant("proj_1", 10, "", t0)
	_, _ = svc.Hold("proj_1", "job_1", 4, "", t0)

	if _, err := svc.Capture("proj_1", "job_1", 5, "", t0); !errors.Is(err, ledger.ErrReservedExceeded) {
		t.Fatalf("capture err = %v", err)
	}
	if _, err := svc.Release("proj_1", "job_1", 5, "", t0); !errors.Is(err, ledger.ErrReservedExceeded) {
		t.Fatalf("release err = %v", err)
	}
	if _, err := svc.Capture("proj_1", "job_1", 4, "", t0); err != nil {
		t.Fatalf("exact capture: %v", err)
	}
	if got := svc.ReservedForJob("job_1"); got != 0 {
		t.Fatalf("reserved = %v, want 0", got)
	}
}

func TestRefundReturnsSpendToAvailable(t *testing.T) {
	svc := ledger.New()
	_, _ = svc.Grant("proj_1", 10, "", t0)
	_, _ = svc.Hold("proj_1", "job_1", 6, "", t0)
	_, _ = svc.Capture("proj_1", "job_1", 6, "", t0)
	if _, err := svc.Refund("proj_1", "job_1", 2, "preempted", t0); err != nil {
		t.Fatalf("refund: %v", err)
	}
	wallet, _ := svc.Wallet("proj_1")
	if wallet.Available != 6 || wallet.Spent != 4 {
		t.Fatalf("wallet = %+v", wallet)
	}
	if _, err := svc.Refund("proj_1", "job_1", 5, "", t0); !errors.Is(err, ledger.ErrSpentExceeded) {
		t.Fatalf("refund err = %v", err)
	}
	if err := svc.Reconcile(); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
}

func TestInvalidAmountsAndUnknownWallet(t *testing.T) {
	svc := ledger.New()
	for _, amount := range []float64{0, -1} {
		if _, err := svc.Grant("proj_1", amount, "", t0); !errors.Is(err, ledger.ErrInvalidAmount) {
			t.Fatalf("grant %v err = %v", amount, err)
		}
	}
	if _, err := svc.Hold("missing", "job_1", 1, "", t0); !errors.Is(err, ledger.ErrUnknownWallet) {
		t.Fatalf("hold missing wallet err = %v", err)
	}
}

func TestConcurrentHoldsNeverOversubscribe(t *testing.T) {
	svc := ledger.New()
	_, _ = svc.Grant("proj_1", 50, "", t0)

	var wg sync.WaitGroup
	var mu sync.Mutex
	succeeded := 0
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.Hold("proj_1", "job_x", 1, "", t0); err == nil {
				mu.Lock()
				succeeded++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if succeeded != 50 {
		t.Fatalf("successful holds = %d, want 50", succeeded)
	}
	wallet, _ := svc.Wallet("proj_1")
	if wallet.Reserved != 50 || wallet.Available != 0 {
		t.Fatalf("wallet = %+v", wallet)
	}
	if err := svc.Reconcile(); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
}

func TestEntriesFilterAndLimit(t *testing.T) {
	svc := ledger.New()
	_, _ = svc.Grant("proj_1", 10, "", t0)
	_, _ = svc.Grant("proj_2", 20, "", t0)
	_, _ = svc.Hold("proj_1", "job_1", 1, "", t0)

	if got := svc.Entries("proj_1", 0); len(got) != 2 {
		t.Fatalf("proj_1 entries = %d", len(got))
	}
	if got := svc.Entries("proj_1", 1); len(got) != 1 || got[0].Kind != ledger.KindHold {
		t.Fatalf("limited entries = %+v", got)
	}
	if got := svc.Wallets(); len(got) != 2 || got[0].ProjectID != "proj_1" {
		t.Fatalf("wallets = %+v", got)
	}
}

func TestAdjustCreditsAddsAndWithdrawsAvailable(t *testing.T) {
	svc := ledger.New()
	_, _ = svc.Grant("proj_1", 20, "seed", t0)
	if _, err := svc.Adjust("proj_1", 10, "ledger.adjust.add", t0); err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := svc.Adjust("proj_1", -5, "ledger.adjust.remove", t0); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	wallet, _ := svc.Wallet("proj_1")
	if wallet.Granted != 25 || wallet.Available != 25 {
		t.Fatalf("wallet = %+v", wallet)
	}
	entries := svc.Entries("proj_1", 0)
	if entries[0].Kind != ledger.KindDebit || entries[0].Amount != 5 {
		t.Fatalf("debit entry = %+v", entries[0])
	}
	if err := svc.Reconcile(); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
}

func TestAdjustCannotClawBackReservedOrSpend(t *testing.T) {
	svc := ledger.New()
	_, _ = svc.Grant("proj_1", 10, "seed", t0)
	_, _ = svc.Hold("proj_1", "job_1", 8, "", t0)
	_, _ = svc.Capture("proj_1", "job_1", 4, "", t0)
	if _, err := svc.Adjust("proj_1", -7, "", t0); !errors.Is(err, ledger.ErrInsufficientCredits) {
		t.Fatalf("err = %v", err)
	}
	if _, err := svc.Adjust("proj_1", -2, "", t0); err != nil {
		t.Fatalf("withdraw available: %v", err)
	}
	wallet, _ := svc.Wallet("proj_1")
	if wallet.Available != 0 || wallet.Reserved != 4 || wallet.Spent != 4 || wallet.Granted != 8 {
		t.Fatalf("wallet = %+v", wallet)
	}
	if err := svc.Reconcile(); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if _, err := svc.Adjust("proj_1", 0, "", t0); !errors.Is(err, ledger.ErrInvalidAmount) {
		t.Fatalf("zero = %v", err)
	}
}
