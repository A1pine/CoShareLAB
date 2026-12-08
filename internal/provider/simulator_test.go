package provider_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/provider"
)

type testClock struct{ at time.Time }

func (c *testClock) Now() time.Time { return c.at }

func (c *testClock) Advance(d time.Duration) { c.at = c.at.Add(d) }

func acquireRequest(gpu domain.GPUModel, key string) provider.AcquireRequest {
	return provider.AcquireRequest{
		JobID: "job_1", AttemptID: "att_1", FencingToken: "fen_1",
		IdempotencyKey: key, GPU: gpu, MinVRAMGB: 0, LeaseTTL: 45 * time.Second,
	}
}

func newSim(t *testing.T, clock *testClock, cfg provider.Config) provider.Adapter {
	t.Helper()
	cfg.Clock = clock.Now
	if cfg.LeaseTTL == 0 {
		cfg.LeaseTTL = 45 * time.Second
	}
	adapter, err := provider.New("simulated", cfg)
	if err != nil {
		t.Fatalf("factory: %v", err)
	}
	return adapter
}

func TestAcquireConfirmStopLifecycle(t *testing.T) {
	clock := &testClock{at: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	adapter := newSim(t, clock, provider.Config{
		Accounts: []provider.AccountConfig{{ID: "acc_1", Label: "Pool", Region: "asia", Credits: 50,
			Eligible: []domain.GPUModel{domain.GPUL4}}},
		Stock: map[domain.GPUModel]int{domain.GPUL4: 1},
	})

	session, err := adapter.Acquire(context.Background(), acquireRequest(domain.GPUL4, "idem_1"))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if session.AccountID != "acc_1" || session.SessionID == "" {
		t.Fatalf("session = %+v", session)
	}

	inventory, _ := adapter.Inventory(context.Background())
	if inventory.Stock[domain.GPUL4] != 0 {
		t.Fatalf("stock = %d, want 0", inventory.Stock[domain.GPUL4])
	}

	ref := session.Ref(acquireRequest(domain.GPUL4, "idem_1"))
	if err := adapter.Confirm(context.Background(), ref); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	sessions, err := adapter.ListSessions(context.Background(), "acc_1")
	if err != nil || len(sessions) != 1 || sessions[0].State != string(domain.SessionReady) {
		t.Fatalf("sessions = %+v err=%v", sessions, err)
	}

	if err := adapter.Stop(context.Background(), ref); err != nil {
		t.Fatalf("stop: %v", err)
	}
	inventory, _ = adapter.Inventory(context.Background())
	if inventory.Stock[domain.GPUL4] != 1 {
		t.Fatalf("stock after stop = %d, want 1", inventory.Stock[domain.GPUL4])
	}
	if sessions, _ := adapter.ListSessions(context.Background(), "acc_1"); len(sessions) != 0 {
		t.Fatalf("session survived stop: %+v", sessions)
	}
}

func TestAcquireIsIdempotentPerKey(t *testing.T) {
	clock := &testClock{at: time.Now()}
	adapter := newSim(t, clock, provider.Config{
		Accounts: []provider.AccountConfig{{ID: "acc_1", Credits: 10, Eligible: []domain.GPUModel{domain.GPUL4}}},
		Stock:    map[domain.GPUModel]int{domain.GPUL4: 2},
	})
	first, err := adapter.Acquire(context.Background(), acquireRequest(domain.GPUL4, "same"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := adapter.Acquire(context.Background(), acquireRequest(domain.GPUL4, "same"))
	if err != nil {
		t.Fatalf("idempotent acquire: %v", err)
	}
	if first.SessionID != second.SessionID {
		t.Fatalf("idempotent acquire created %s and %s", first.SessionID, second.SessionID)
	}
	inventory, _ := adapter.Inventory(context.Background())
	if inventory.Stock[domain.GPUL4] != 1 {
		t.Fatalf("stock = %d, want 1", inventory.Stock[domain.GPUL4])
	}
}

func TestSameAccountSameModelReturns412(t *testing.T) {
	clock := &testClock{at: time.Now()}
	adapter := newSim(t, clock, provider.Config{
		Accounts: []provider.AccountConfig{{ID: "acc_1", Credits: 10, Eligible: []domain.GPUModel{domain.GPUL4}}},
		Stock:    map[domain.GPUModel]int{domain.GPUL4: 2},
	})
	if _, err := adapter.Acquire(context.Background(), acquireRequest(domain.GPUL4, "k1")); err != nil {
		t.Fatal(err)
	}
	_, err := adapter.Acquire(context.Background(), acquireRequest(domain.GPUL4, "k2"))
	if provider.Classify(err) != provider.FailureConflict {
		t.Fatalf("class = %s, want conflict (err=%v)", provider.Classify(err), err)
	}
	var providerErr *provider.Error
	if !errors.As(err, &providerErr) || providerErr.HTTPStatus != 412 {
		t.Fatalf("http status = %+v", providerErr)
	}
}

func TestSecondAccountServesWhenFirstConflicts(t *testing.T) {
	clock := &testClock{at: time.Now()}
	adapter := newSim(t, clock, provider.Config{
		Accounts: []provider.AccountConfig{
			{ID: "acc_1", Credits: 10, Eligible: []domain.GPUModel{domain.GPUL4}},
			{ID: "acc_2", Credits: 10, Eligible: []domain.GPUModel{domain.GPUL4}},
		},
		Stock: map[domain.GPUModel]int{domain.GPUL4: 2},
	})
	first, err := adapter.Acquire(context.Background(), acquireRequest(domain.GPUL4, "k1"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := adapter.Acquire(context.Background(), acquireRequest(domain.GPUL4, "k2"))
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	if first.AccountID == second.AccountID {
		t.Fatalf("both acquires used %s", first.AccountID)
	}
}

func TestIneligibleAndBalanceAndRegion(t *testing.T) {
	clock := &testClock{at: time.Now()}
	adapter := newSim(t, clock, provider.Config{
		Accounts: []provider.AccountConfig{
			{ID: "acc_t4", Region: "asia", Credits: 10, Eligible: []domain.GPUModel{domain.GPUT4}},
			{ID: "acc_broke", Region: "us", Credits: 0, Eligible: []domain.GPUModel{domain.GPUL4}},
		},
		Stock: map[domain.GPUModel]int{domain.GPUL4: 2, domain.GPUT4: 2, domain.GPUH100: 1},
	})

	if _, err := adapter.Acquire(context.Background(), acquireRequest(domain.GPUL4, "k1")); provider.Classify(err) != provider.FailureBalance {
		t.Fatalf("class = %s, want balance", provider.Classify(err))
	}

	req := acquireRequest(domain.GPUH100, "k2")
	req.GPU = domain.GPUH100
	if _, err := adapter.Acquire(context.Background(), req); provider.Classify(err) != provider.FailureIneligible {
		t.Fatalf("class = %s, want ineligible", provider.Classify(err))
	}

	regionReq := acquireRequest(domain.GPUL4, "k3")
	regionReq.Regions = []string{"eu"}
	if _, err := adapter.Acquire(context.Background(), regionReq); provider.Classify(err) != provider.FailureIneligible {
		t.Fatalf("region class = %s, want ineligible", provider.Classify(err))
	}
}

func TestInventoryExhaustedReturns503(t *testing.T) {
	clock := &testClock{at: time.Now()}
	adapter := newSim(t, clock, provider.Config{
		Accounts: []provider.AccountConfig{{ID: "acc_1", Credits: 10, Eligible: []domain.GPUModel{domain.GPUL4}}},
		Stock:    map[domain.GPUModel]int{domain.GPUL4: 0},
	})
	_, err := adapter.Acquire(context.Background(), acquireRequest(domain.GPUL4, "k1"))
	var providerErr *provider.Error
	if !errors.As(err, &providerErr) || providerErr.HTTPStatus != 503 {
		t.Fatalf("err = %v", err)
	}
	if !provider.Retryable(provider.Classify(err)) {
		t.Fatal("503 must be retryable")
	}
}

func TestFencingMismatchCannotStopSession(t *testing.T) {
	clock := &testClock{at: time.Now()}
	adapter := newSim(t, clock, provider.Config{
		Accounts: []provider.AccountConfig{{ID: "acc_1", Credits: 10, Eligible: []domain.GPUModel{domain.GPUL4}}},
		Stock:    map[domain.GPUModel]int{domain.GPUL4: 1},
	})
	session, err := adapter.Acquire(context.Background(), acquireRequest(domain.GPUL4, "k1"))
	if err != nil {
		t.Fatal(err)
	}
	ref := session.Ref(acquireRequest(domain.GPUL4, "k1"))
	ref.FencingToken = "stale"
	if err := adapter.Stop(context.Background(), ref); provider.Classify(err) != provider.FailureFenced {
		t.Fatalf("class = %s, want fencing", provider.Classify(err))
	}
	if inventory, _ := adapter.Inventory(context.Background()); inventory.Stock[domain.GPUL4] != 0 {
		t.Fatal("stale stop must not release the GPU")
	}
}

func TestExpiredLeaseCannotBeConfirmed(t *testing.T) {
	clock := &testClock{at: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	adapter := newSim(t, clock, provider.Config{
		Accounts: []provider.AccountConfig{{ID: "acc_1", Credits: 10, Eligible: []domain.GPUModel{domain.GPUL4}}},
		Stock:    map[domain.GPUModel]int{domain.GPUL4: 1},
	})
	session, err := adapter.Acquire(context.Background(), acquireRequest(domain.GPUL4, "k1"))
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(46 * time.Second)
	ref := session.Ref(acquireRequest(domain.GPUL4, "k1"))
	if err := adapter.Confirm(context.Background(), ref); provider.Classify(err) != provider.FailureTimeout {
		t.Fatalf("class = %s, want timeout", provider.Classify(err))
	}
}

func TestReclaimedFaultReleasesStock(t *testing.T) {
	clock := &testClock{at: time.Now()}
	adapter := newSim(t, clock, provider.Config{
		Accounts:  []provider.AccountConfig{{ID: "acc_1", Credits: 10, Eligible: []domain.GPUModel{domain.GPUL4}}},
		Stock:     map[domain.GPUModel]int{domain.GPUL4: 1},
		FaultRate: 1,
		Seed:      7,
	})
	session, err := adapter.Acquire(context.Background(), acquireRequest(domain.GPUL4, "k1"))
	if err != nil {
		t.Fatal(err)
	}
	ref := session.Ref(acquireRequest(domain.GPUL4, "k1"))
	if err := adapter.Confirm(context.Background(), ref); provider.Classify(err) != provider.FailureReclaimed {
		t.Fatalf("class = %s, want reclaimed", provider.Classify(err))
	}
	if inventory, _ := adapter.Inventory(context.Background()); inventory.Stock[domain.GPUL4] != 1 {
		t.Fatalf("stock = %d, want restored", inventory.Stock[domain.GPUL4])
	}
}

func TestFactoryRejectsUnknownAdapter(t *testing.T) {
	if _, err := provider.New("colab-real", provider.DefaultConfig()); err == nil {
		t.Fatal("unknown adapter must fail")
	}
}
