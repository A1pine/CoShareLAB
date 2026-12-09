// Package provider defines the port between the control plane and a GPU
// provider, plus a simulated Colab adapter. The control plane never talks to
// Google directly; it only addresses sessions with a fenced triple.
package provider

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
)

// FailureClass is the normalized meaning of a provider refusal. The UI maps
// these classes to distinct actions; they must never collapse into "failed".
type FailureClass string

const (
	FailureInventory  FailureClass = "INVENTORY_UNAVAILABLE" // 503, try another model
	FailureConflict   FailureClass = "ACCOUNT_CONFLICT"      // 412, skip account+model
	FailureIneligible FailureClass = "INELIGIBLE"            // permanent for account+model
	FailureQuota      FailureClass = "QUOTA_EXHAUSTED"       // permanent for account+model
	FailureTimeout    FailureClass = "TIMEOUT"               // probe before retrying
	FailureReclaimed  FailureClass = "RECLAIMED"             // resume from checkpoint
	FailureBalance    FailureClass = "BALANCE_EXHAUSTED"     // release hold, notify
	FailureFenced     FailureClass = "FENCING_MISMATCH"      // stale controller, stop
	FailureUnknown    FailureClass = "UNKNOWN"
)

// Error is a classified provider failure. HTTPStatus mirrors the upstream
// signal when one exists (503, 412, 409, 504).
type Error struct {
	Class      FailureClass
	GPU        domain.GPUModel
	AccountID  string
	HTTPStatus int
	RetryAfter time.Duration
	Message    string
}

func (e *Error) Error() string {
	return fmt.Sprintf("provider: %s (gpu=%s account=%s status=%d): %s",
		e.Class, e.GPU, e.AccountID, e.HTTPStatus, e.Message)
}

// Classify extracts the failure class, defaulting to unknown.
func Classify(err error) FailureClass {
	var providerErr *Error
	if errors.As(err, &providerErr) {
		return providerErr.Class
	}
	return FailureUnknown
}

// Retryable reports whether the same candidate may be retried later.
func Retryable(class FailureClass) bool {
	switch class {
	case FailureInventory, FailureTimeout, FailureUnknown:
		return true
	}
	return false
}

// SessionRef addresses a remote session. All four fields are mandatory; this
// is what prevents stopping "some L4" or "all sessions".
type SessionRef struct {
	JobID        string
	AttemptID    string
	AccountID    string
	SessionID    string
	FencingToken string
}

// Validate rejects incomplete references.
func (r SessionRef) Validate() error {
	if r.JobID == "" || r.AttemptID == "" || r.AccountID == "" || r.SessionID == "" || r.FencingToken == "" {
		return fmt.Errorf("provider: incomplete session reference")
	}
	return nil
}

// AcquireRequest asks for one GPU. CandidateGPUs is ordered by preference.
type AcquireRequest struct {
	JobID          string
	AttemptID      string
	FencingToken   string
	IdempotencyKey string
	GPU            domain.GPUModel
	MinVRAMGB      int
	Regions        []string
	LeaseTTL       time.Duration
}

// AcquiredSession is a granted but not yet confirmed runtime.
type AcquiredSession struct {
	SessionID         string
	AccountID         string
	GPU               domain.GPUModel
	Region            string
	ExpiresAt         time.Time
	ProviderCostUnits float64
}

// Ref builds the fenced reference for the acquired session.
func (a AcquiredSession) Ref(req AcquireRequest) SessionRef {
	return SessionRef{
		JobID:        req.JobID,
		AttemptID:    req.AttemptID,
		AccountID:    a.AccountID,
		SessionID:    a.SessionID,
		FencingToken: req.FencingToken,
	}
}

// Usage is the external balance of one account.
type Usage struct {
	AccountID        string    `json:"accountId"`
	CreditsRemaining float64   `json:"creditsRemaining"`
	ProbedAt         time.Time `json:"probedAt"`
}

// AccountView is the admin-facing state of a managed account. End users never
// see it; they only see aggregate GPU capability.
type AccountView struct {
	ID             string            `json:"id"`
	Label          string            `json:"label"`
	Region         string            `json:"region"`
	Credits        float64           `json:"credits"`
	Eligible       []domain.GPUModel `json:"eligible"`
	ActiveSessions int               `json:"activeSessions"`
	LastProbeAt    time.Time         `json:"lastProbeAt"`
}

// Inventory is stock plus account state.
type Inventory struct {
	Stock     map[domain.GPUModel]int `json:"stock"`
	Accounts  []AccountView           `json:"accounts"`
	UpdatedAt time.Time               `json:"updatedAt"`
}

// RemoteSession is the provider's view of a runtime.
type RemoteSession struct {
	ID             string          `json:"id"`
	AccountID      string          `json:"accountId"`
	JobID          string          `json:"jobId"`
	AttemptID      string          `json:"attemptId"`
	GPU            domain.GPUModel `json:"gpu"`
	State          string          `json:"state"`
	CreatedAt      time.Time       `json:"createdAt"`
	LeaseExpiresAt time.Time       `json:"leaseExpiresAt"`
	Region         string          `json:"region,omitempty"`
	FencingToken   string          `json:"-"`
}

// AccountAdmin is implemented by providers that can register accounts at
// runtime. The admin console uses it after a Colab account is authenticated.
type AccountAdmin interface {
	Adapter
	AddAccount(config AccountConfig) error
	RemoveAccount(accountID string) error
}

// Adapter is the provider port. Every mutating call must carry a complete
// SessionRef and be idempotent for a given idempotency key.
type Adapter interface {
	Name() string
	Inventory(ctx context.Context) (Inventory, error)
	ProbeUsage(ctx context.Context, accountID string) (Usage, error)
	ListSessions(ctx context.Context, accountID string) ([]RemoteSession, error)
	Acquire(ctx context.Context, req AcquireRequest) (AcquiredSession, error)
	Confirm(ctx context.Context, ref SessionRef) error
	Checkpoint(ctx context.Context, ref SessionRef) error
	Stop(ctx context.Context, ref SessionRef) error
}
