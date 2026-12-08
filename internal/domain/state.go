// Package domain holds the entities and invariants of CoShareLAB. It depends on
// nothing else in the project, which keeps the rules of the platform reviewable
// in isolation.
package domain

import "time"

// State is the lifecycle of a logical job. The graph mirrors the design
// document; every edge is intentional, and anything not listed is rejected.
type State string

const (
	StateDraft         State = "DRAFT"
	StateValidating    State = "VALIDATING"
	StateWaitingBudget State = "WAITING_BUDGET"
	StateQueued        State = "QUEUED"
	StateClaiming      State = "CLAIMING"
	StateOffered       State = "OFFERED"
	StateStarting      State = "STARTING"
	StateSmokeTest     State = "SMOKE_TEST"
	StateRunning       State = "RUNNING"
	StateCheckpointing State = "CHECKPOINTING"
	StateFinalizing    State = "FINALIZING"
	StateSucceeded     State = "SUCCEEDED"

	// Side branches.
	StateRetrying  State = "RETRYING"
	StateRequeued  State = "REQUEUED"
	StatePreempted State = "PREEMPTED"
	StateExpired   State = "EXPIRED"
	StateFailed    State = "FAILED"
	StateCancelled State = "CANCELLED"
)

// transitions is the complete edge set. A job can only leave a state through
// one of these edges; Transition enforces it.
var transitions = map[State][]State{
	StateDraft:         {StateValidating},
	StateValidating:    {StateWaitingBudget, StateQueued, StateFailed},
	StateWaitingBudget: {StateQueued, StateCancelled, StateExpired},
	StateQueued:        {StateClaiming, StateCancelled, StateWaitingBudget, StateExpired},
	StateClaiming:      {StateOffered, StateQueued, StateRetrying, StateFailed, StateCancelled, StateWaitingBudget, StateExpired},
	StateOffered:       {StateStarting, StateQueued, StateRetrying, StateCancelled},
	StateStarting:      {StateSmokeTest, StateRetrying, StateFailed, StateCancelled},
	StateSmokeTest:     {StateRunning, StateRetrying, StateFailed, StateCancelled},
	StateRunning:       {StateCheckpointing, StateFinalizing, StateRequeued, StatePreempted, StateExpired, StateCancelled, StateFailed},
	StateCheckpointing: {StateRunning, StateFinalizing, StateRequeued, StateCancelled},
	StateFinalizing:    {StateSucceeded, StateFailed},
	StateRetrying:      {StateQueued, StateFailed, StateCancelled},
	StateRequeued:      {StateQueued, StateWaitingBudget, StateCancelled},
	StatePreempted:     {StateQueued, StateCancelled},
	StateExpired:       {StateQueued, StateCancelled},
	StateFailed:        {StateQueued},
	StateCancelled:     {StateQueued},
	StateSucceeded:     {StateQueued},
}

// CanTransitionTo reports whether the edge from s to next exists.
func (s State) CanTransitionTo(next State) bool {
	for _, candidate := range transitions[s] {
		if candidate == next {
			return true
		}
	}
	return false
}

// Terminal reports whether the state ends an execution cycle. Terminal jobs
// still accept a retry action, which moves them back to Queued.
func (s State) Terminal() bool {
	switch s {
	case StateSucceeded, StateFailed, StateCancelled, StateExpired:
		return true
	}
	return false
}

// OccupiesResources reports whether the job may be holding a GPU or a hold.
func (s State) OccupiesResources() bool {
	switch s {
	case StateClaiming, StateOffered, StateStarting, StateSmokeTest,
		StateRunning, StateCheckpointing, StateFinalizing:
		return true
	}
	return false
}

// MessageKey returns the stable i18n key for the state label.
func (s State) MessageKey() string { return "state." + string(s) }

// Transition is an immutable audit record appended on every state change.
type Transition struct {
	From         State     `json:"from"`
	To           State     `json:"to"`
	ReasonCode   string    `json:"reasonCode"`
	Actor        string    `json:"actor"`
	At           time.Time `json:"at"`
	SessionID    string    `json:"sessionId,omitempty"`
	AttemptID    string    `json:"attemptId,omitempty"`
	CreditEffect string    `json:"creditEffect,omitempty"`
	MessageKey   string    `json:"messageKey"`
}

// Reason codes are stable identifiers used by the API, tests and reason
// mapping. They are deliberately granular because the UI must explain cause.
const (
	ReasonSubmitted          = "submitted"
	ReasonValidated          = "validated"
	ReasonValidationFailed   = "validation_failed"
	ReasonBudgetHeld         = "budget_held"
	ReasonBudgetInsufficient = "insufficient_credits"
	ReasonQueued             = "queued"
	ReasonClaimStarted       = "claim_started"
	ReasonClaimSucceeded     = "claim_succeeded"
	ReasonInventoryEmpty     = "inventory_unavailable"
	ReasonAccountConflict    = "account_conflict_412"
	ReasonIneligible         = "gpu_ineligible"
	ReasonQuotaExhausted     = "quota_exhausted"
	ReasonBalanceExhausted   = "provider_balance_exhausted"
	ReasonProviderTimeout    = "provider_timeout"
	ReasonLeaseExpired       = "lease_expired"
	ReasonSessionReady       = "session_ready"
	ReasonStarted            = "started"
	ReasonSmokeStarted       = "smoke_test_started"
	ReasonSmokePassed        = "smoke_test_passed"
	ReasonCheckpointDone     = "checkpoint_done"
	ReasonFinalizing         = "finalizing"
	ReasonSmokeFailed        = "smoke_test_failed"
	ReasonCheckpointed       = "checkpointed"
	ReasonFinalized          = "finalized"
	ReasonPreempted          = "preempted"
	ReasonReclaimed          = "machine_reclaimed"
	ReasonRuntimeExceeded    = "max_runtime_exceeded"
	ReasonBudgetWarning      = "budget_warning"
	ReasonBudgetHardStop     = "budget_hard_stop"
	ReasonRetryRequested     = "retry_requested"
	ReasonCancelled          = "cancelled"
	ReasonGPUPolicyExpanded  = "gpu_policy_expanded"
	ReasonFallbackEnabled    = "fallback_enabled"
	ReasonMigrationEnabled   = "migration_enabled"
	ReasonMaxWaitExceeded    = "max_wait_exceeded"
	ReasonOrphanReaped       = "orphan_reaped"
)
