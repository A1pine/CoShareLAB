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
	StateQueued:        {StateClaiming, StateCancelled, StateWaitingBudget},
	StateClaiming:      {StateOffered, StateQueued, StateRetrying, StateFailed, StateCancelled, StateWaitingBudget},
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

// stateMessages is the only place user-facing status copy lives. The console
// renders it verbatim so that a 503 never reads as "request failed".
var stateMessages = map[State]string{
	StateDraft:         "任务已保存，尚未提交",
	StateValidating:    "正在检查输入、命令和显存需求",
	StateWaitingBudget: "积分不足，等待预算释放",
	StateQueued:        "正在等待满足条件的 GPU",
	StateClaiming:      "正在按候选顺序申请 GPU",
	StateOffered:       "已为你锁定 GPU，45 秒内确认",
	StateStarting:      "GPU 已分配，正在准备运行环境",
	StateSmokeTest:     "正在运行短样本，验证显存和依赖",
	StateRunning:       "试跑成功，正在执行完整任务",
	StateCheckpointing: "正在写入并上传 Checkpoint",
	StateFinalizing:    "正在上传结果和 Checkpoint",
	StateSucceeded:     "结果已保存，可以下载",
	StateRetrying:      "本次启动失败，正在准备重试",
	StateRequeued:      "机器已回收，任务已重新排队",
	StatePreempted:     "已让出 GPU，等待从 Checkpoint 继续",
	StateExpired:       "已超过最长等待时间",
	StateFailed:        "任务失败，需要修改参数或输入",
	StateCancelled:     "已停止运行并释放剩余积分",
}

// UserMessage returns the localized status copy shown in the console.
func (s State) UserMessage() string {
	if message, ok := stateMessages[s]; ok {
		return message
	}
	return string(s)
}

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
	UserMessage  string    `json:"userMessage"`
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
	ReasonStarted            = "started"
	ReasonSmokePassed        = "smoke_test_passed"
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
)
