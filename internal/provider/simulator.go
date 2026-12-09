package provider

import (
	"context"
	"fmt"
	"math/rand"
	"sort"
	"sync"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
)

// AccountConfig seeds one managed Google account.
type AccountConfig struct {
	ID       string
	Label    string
	Region   string
	Credits  float64
	Eligible []domain.GPUModel
}

// Config seeds the simulator. A zero LeaseTTL falls back to 45 seconds; a nil
// clock falls back to time.Now; a zero Seed falls back to 1.
type Config struct {
	Accounts  []AccountConfig
	Stock     map[domain.GPUModel]int
	LeaseTTL  time.Duration
	FaultRate float64
	Seed      int64
	Clock     func() time.Time
}

// New is the adapter factory. The control plane selects an implementation by
// name, which keeps a future real Colab adapter a one-line wiring change.
func New(kind string, cfg Config) (Adapter, error) {
	switch kind {
	case "simulated", "sim", "":
		return NewSimulator(cfg), nil
	default:
		return nil, fmt.Errorf("provider: unsupported adapter %q", kind)
	}
}

// DefaultConfig seeds a plausible shared pool for local runs.
func DefaultConfig() Config {
	return Config{
		Accounts: []AccountConfig{
			{ID: "acc_pool_a", Label: "Simulated Colab Pool A", Region: "asia", Credits: 120,
				Eligible: []domain.GPUModel{domain.GPUT4, domain.GPUL4, domain.GPUA100, domain.GPUG4}},
			{ID: "acc_pool_b", Label: "Simulated Colab Pool B", Region: "us", Credits: 80,
				Eligible: []domain.GPUModel{domain.GPUT4, domain.GPUL4, domain.GPUA100}},
			{ID: "acc_pool_c", Label: "Simulated Colab Pool C", Region: "asia", Credits: 40,
				Eligible: []domain.GPUModel{domain.GPUT4, domain.GPUL4}},
		},
		Stock: map[domain.GPUModel]int{
			domain.GPUT4: 3, domain.GPUL4: 2, domain.GPUA100: 1,
			domain.GPUG4: 1, domain.GPUH100: 1,
		},
		LeaseTTL:  45 * time.Second,
		FaultRate: 0,
		Seed:      1,
	}
}

type simAccount struct {
	config    AccountConfig
	credits   float64
	lastProbe time.Time
}

// Simulator is a deterministic Colab stand-in. It models stock, per-account
// same-model exclusivity, eligibility, credit exhaustion and lease expiry.
type Simulator struct {
	mu        sync.Mutex
	accounts  map[string]*simAccount
	order     []string
	stock     map[domain.GPUModel]int
	sessions  map[string]*RemoteSession
	byKey     map[string]string // idempotency key -> session id
	leaseTTL  time.Duration
	faultRate float64
	clock     func() time.Time
	rng       *rand.Rand
	cursor    int
}

// NewSimulator builds a simulator from config.
func NewSimulator(cfg Config) *Simulator {
	sim := &Simulator{
		accounts:  make(map[string]*simAccount, len(cfg.Accounts)),
		stock:     make(map[domain.GPUModel]int),
		sessions:  make(map[string]*RemoteSession),
		byKey:     make(map[string]string),
		leaseTTL:  cfg.LeaseTTL,
		faultRate: cfg.FaultRate,
		clock:     cfg.Clock,
		rng:       rand.New(rand.NewSource(cfg.Seed)),
	}
	if sim.leaseTTL <= 0 {
		sim.leaseTTL = 45 * time.Second
	}
	if sim.clock == nil {
		sim.clock = time.Now
	}
	if sim.rng == nil {
		sim.rng = rand.New(rand.NewSource(1))
	}
	for _, account := range cfg.Accounts {
		eligible := account.Eligible
		if len(eligible) == 0 {
			eligible = allGPUModels()
		}
		credits := account.Credits
		copied := account
		copied.Eligible = append([]domain.GPUModel(nil), eligible...)
		sim.accounts[account.ID] = &simAccount{config: copied, credits: credits}
		sim.order = append(sim.order, account.ID)
	}
	for model, count := range cfg.Stock {
		sim.stock[model] = count
	}
	return sim
}

// Name implements Adapter.
func (s *Simulator) Name() string { return "simulated" }

// Inventory implements Adapter.
func (s *Simulator) Inventory(_ context.Context) (Inventory, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stock := make(map[domain.GPUModel]int, len(s.stock))
	for model, count := range s.stock {
		stock[model] = count
	}
	accounts := make([]AccountView, 0, len(s.order))
	for _, id := range s.order {
		account := s.accounts[id]
		active := 0
		for _, session := range s.sessions {
			if session.AccountID == id {
				active++
			}
		}
		accounts = append(accounts, AccountView{
			ID: account.config.ID, Label: account.config.Label, Region: account.config.Region,
			Credits: round2(account.credits), Eligible: append([]domain.GPUModel(nil), account.config.Eligible...),
			ActiveSessions: active, LastProbeAt: account.lastProbe,
		})
	}
	return Inventory{Stock: stock, Accounts: accounts, UpdatedAt: s.clock()}, nil
}

// ProbeUsage implements Adapter.
func (s *Simulator) ProbeUsage(_ context.Context, accountID string) (Usage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	account, ok := s.accounts[accountID]
	if !ok {
		return Usage{}, &Error{Class: FailureUnknown, AccountID: accountID, Message: "unknown account"}
	}
	account.lastProbe = s.clock()
	return Usage{AccountID: accountID, CreditsRemaining: round2(account.credits), ProbedAt: account.lastProbe}, nil
}

// ListSessions implements Adapter.
func (s *Simulator) ListSessions(_ context.Context, accountID string) ([]RemoteSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.accounts[accountID]; !ok {
		return nil, &Error{Class: FailureUnknown, AccountID: accountID, Message: "unknown account"}
	}
	out := make([]RemoteSession, 0)
	for _, session := range s.sessions {
		if session.AccountID != accountID {
			continue
		}
		copied := *session
		out = append(out, copied)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// Acquire implements Adapter. It checks stock, eligibility, same-model
// conflicts, region and balance in that order, and returns a classified error
// that the scheduler can act on without guessing.
func (s *Simulator) Acquire(_ context.Context, req AcquireRequest) (AcquiredSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if req.JobID == "" || req.AttemptID == "" || req.FencingToken == "" {
		return AcquiredSession{}, &Error{Class: FailureUnknown, GPU: req.GPU, Message: "incomplete acquire request"}
	}
	if req.IdempotencyKey != "" {
		if id, ok := s.byKey[req.IdempotencyKey]; ok {
			if session, ok := s.sessions[id]; ok {
				return acquiredFrom(session), nil
			}
		}
	}
	now := s.clock()
	if s.stock[req.GPU] <= 0 {
		return AcquiredSession{}, &Error{
			Class: FailureInventory, GPU: req.GPU, HTTPStatus: 503,
			RetryAfter: 15 * time.Second, Message: "no capacity for this GPU class",
		}
	}

	eligibleCount, conflictCount, balanceCount := 0, 0, 0
	candidates := make([]*simAccount, 0, len(s.order))
	for _, id := range s.order {
		account := s.accounts[id]
		if !accountEligible(account, req) {
			continue
		}
		eligibleCount++
		if account.credits <= 0 {
			balanceCount++
			continue
		}
		if accountHasModel(s.sessions, id, req.GPU) {
			conflictCount++
			continue
		}
		candidates = append(candidates, account)
	}
	switch {
	case eligibleCount == 0:
		return AcquiredSession{}, &Error{
			Class: FailureIneligible, GPU: req.GPU,
			Message: "no account is eligible for this GPU class",
		}
	case len(candidates) == 0 && conflictCount > 0:
		return AcquiredSession{}, &Error{
			Class: FailureConflict, GPU: req.GPU, HTTPStatus: 412,
			Message: "every eligible account already holds this GPU class",
		}
	case len(candidates) == 0 && balanceCount > 0:
		return AcquiredSession{}, &Error{
			Class: FailureBalance, GPU: req.GPU, HTTPStatus: 402,
			Message: "eligible accounts have no external credits",
		}
	case len(candidates) == 0:
		return AcquiredSession{}, &Error{
			Class: FailureInventory, GPU: req.GPU, HTTPStatus: 503,
			Message: "no account can currently serve this GPU class",
		}
	}

	// Round-robin across accounts so one pool is not drained first.
	account := candidates[s.cursor%len(candidates)]
	s.cursor++

	s.stock[req.GPU]--
	account.credits = round2(account.credits - 1)
	session := &RemoteSession{
		ID:             domain.NewID("ses"),
		AccountID:      account.config.ID,
		JobID:          req.JobID,
		AttemptID:      req.AttemptID,
		GPU:            req.GPU,
		State:          string(domain.SessionAssigned),
		CreatedAt:      now,
		LeaseExpiresAt: now.Add(s.leaseTTL),
		Region:         account.config.Region,
		FencingToken:   req.FencingToken,
	}
	s.sessions[session.ID] = session
	if req.IdempotencyKey != "" {
		s.byKey[req.IdempotencyKey] = session.ID
	}
	return acquiredFrom(session), nil
}

// Confirm implements Adapter. It materializes the runtime and may inject a
// reclaim fault, which the caller must treat as resumable rather than failed.
func (s *Simulator) Confirm(_ context.Context, ref SessionRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, err := s.fencedLocked(ref)
	if err != nil {
		return err
	}
	if !s.clock().Before(session.LeaseExpiresAt) {
		return &Error{Class: FailureTimeout, GPU: session.GPU, AccountID: session.AccountID,
			HTTPStatus: 504, Message: "confirmation lease expired"}
	}
	if s.faultRate > 0 && s.rng.Float64() < s.faultRate {
		s.releaseLocked(session)
		return &Error{Class: FailureReclaimed, GPU: session.GPU, AccountID: session.AccountID,
			Message: "runtime reclaimed during startup"}
	}
	session.State = string(domain.SessionReady)
	return nil
}

// Checkpoint implements Adapter.
func (s *Simulator) Checkpoint(_ context.Context, ref SessionRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, err := s.fencedLocked(ref)
	if err != nil {
		return err
	}
	switch session.State {
	case string(domain.SessionReady), string(domain.SessionBusy), string(domain.SessionIdle):
		return nil
	default:
		return &Error{Class: FailureUnknown, GPU: session.GPU, AccountID: session.AccountID,
			Message: "cannot checkpoint a session in state " + session.State}
	}
}

// Stop implements Adapter. Stopping is fenced and idempotent: a stale token is
// rejected, an already-stopped session is a no-op.
func (s *Simulator) Stop(_ context.Context, ref SessionRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ref.Validate(); err != nil {
		return &Error{Class: FailureFenced, Message: err.Error(), HTTPStatus: 409}
	}
	session, ok := s.sessions[ref.SessionID]
	if !ok {
		return nil
	}
	if session.FencingToken != ref.FencingToken || session.JobID != ref.JobID ||
		session.AttemptID != ref.AttemptID || session.AccountID != ref.AccountID {
		return &Error{Class: FailureFenced, GPU: session.GPU, AccountID: ref.AccountID,
			HTTPStatus: 409, Message: "fencing token does not own this session"}
	}
	s.releaseLocked(session)
	return nil
}

func (s *Simulator) fencedLocked(ref SessionRef) (*RemoteSession, error) {
	if err := ref.Validate(); err != nil {
		return nil, &Error{Class: FailureFenced, Message: err.Error(), HTTPStatus: 409}
	}
	session, ok := s.sessions[ref.SessionID]
	if !ok {
		return nil, &Error{Class: FailureTimeout, AccountID: ref.AccountID,
			HTTPStatus: 504, Message: "session no longer exists"}
	}
	if session.FencingToken != ref.FencingToken || session.JobID != ref.JobID ||
		session.AttemptID != ref.AttemptID || session.AccountID != ref.AccountID {
		return nil, &Error{Class: FailureFenced, GPU: session.GPU, AccountID: ref.AccountID,
			HTTPStatus: 409, Message: "fencing token does not own this session"}
	}
	return session, nil
}

// AddAccount registers a runtime-authenticated account. It is idempotent only
// in the sense that a duplicate ID is rejected; the caller checks first.
func (s *Simulator) AddAccount(config AccountConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if config.ID == "" {
		return fmt.Errorf("provider: account id is required")
	}
	if _, exists := s.accounts[config.ID]; exists {
		return fmt.Errorf("provider: account %q already exists", config.ID)
	}
	eligible := config.Eligible
	if len(eligible) == 0 {
		eligible = allGPUModels()
	}
	credits := config.Credits
	if credits == 0 {
		credits = 100
	}
	copied := config
	copied.Eligible = append([]domain.GPUModel(nil), eligible...)
	s.accounts[config.ID] = &simAccount{config: copied, credits: credits}
	s.order = append(s.order, config.ID)
	return nil
}

// RemoveAccount unregisters an account. An account with live sessions cannot be
// removed; draining it first prevents orphaned GPUs.
func (s *Simulator) RemoveAccount(accountID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.accounts[accountID]; !exists {
		return fmt.Errorf("provider: account %q not found", accountID)
	}
	for _, session := range s.sessions {
		if session.AccountID == accountID {
			return fmt.Errorf("provider: account %q has active sessions", accountID)
		}
	}
	delete(s.accounts, accountID)
	order := make([]string, 0, len(s.order))
	for _, id := range s.order {
		if id != accountID {
			order = append(order, id)
		}
	}
	s.order = order
	return nil
}

func (s *Simulator) releaseLocked(session *RemoteSession) {
	s.stock[session.GPU]++
	delete(s.sessions, session.ID)
}

func accountEligible(account *simAccount, req AcquireRequest) bool {
	if account.credits < 0 {
		return false
	}
	allowed := false
	for _, model := range account.config.Eligible {
		if model == req.GPU {
			allowed = true
			break
		}
	}
	if !allowed {
		return false
	}
	if len(req.Regions) > 0 {
		for _, region := range req.Regions {
			if region == account.config.Region {
				return true
			}
		}
		return false
	}
	return true
}

func accountHasModel(sessions map[string]*RemoteSession, accountID string, model domain.GPUModel) bool {
	for _, session := range sessions {
		if session.AccountID == accountID && session.GPU == model {
			return true
		}
	}
	return false
}

func acquiredFrom(session *RemoteSession) AcquiredSession {
	return AcquiredSession{
		SessionID: session.ID, AccountID: session.AccountID, GPU: session.GPU,
		ExpiresAt: session.LeaseExpiresAt, Region: session.Region, ProviderCostUnits: 0.4,
	}
}

func allGPUModels() []domain.GPUModel {
	return []domain.GPUModel{domain.GPUT4, domain.GPUL4, domain.GPUA100, domain.GPUG4, domain.GPUH100}
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}
