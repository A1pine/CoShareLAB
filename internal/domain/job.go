package domain

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/cosharelab/cosharelab/internal/i18n"
)

// NewID returns a short, sortable-enough identifier with a domain prefix, e.g.
// "job_9f1c2ab3d4e5". Uniqueness is sufficient for the control plane slice.
func NewID(prefix string) string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		// crypto/rand failure is unrecoverable for identity; fall back to time.
		return fmt.Sprintf("%s_%x", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(raw[:])
}

// QOS is a service tier. It influences priority, price multiplier and maximum
// runtime; it can never be bought with a large balance alone.
type QOS string

const (
	QOSInteractive   QOS = "interactive"
	QOSStandard      QOS = "standard"
	QOSBatch         QOS = "batch"
	QOSOpportunistic QOS = "opportunistic"
	QOSReserved      QOS = "reserved"
	QOSUrgent        QOS = "urgent"
)

// GPUModel identifies a schedulable accelerator class.
type GPUModel string

const (
	GPUT4   GPUModel = "T4"
	GPUL4   GPUModel = "L4"
	GPUA100 GPUModel = "A100"
	GPUG4   GPUModel = "G4"
	GPUH100 GPUModel = "H100"
)

// InputRef points at a durable artifact. The control plane never reads bytes.
type InputRef struct {
	ArtifactID string `json:"artifactId"`
	Name       string `json:"name,omitempty"`
	SizeBytes  int64  `json:"sizeBytes,omitempty"`
}

// Execution describes what runs on the remote machine.
type Execution struct {
	Command                string `json:"command"`
	SmokeTestCommand       string `json:"smokeTestCommand,omitempty"`
	SmokeTestSeconds       int    `json:"smokeTestSeconds"`
	MaxRuntimeMinutes      int    `json:"maxRuntimeMinutes"`
	CheckpointIntervalMins int    `json:"checkpointIntervalMinutes"`
	OutputDirectory        string `json:"outputDirectory,omitempty"`
	RetainCheckpoints      bool   `json:"retainCheckpoints,omitempty"`
}

// ResourcePolicy is a capability constraint, not a GPU name filter.
type ResourcePolicy struct {
	GPUPreference   []GPUModel `json:"gpuPreference"`
	MinVRAMGB       int        `json:"minVramGb"`
	AllowFallback   bool       `json:"allowFallback"`
	AllowMigration  bool       `json:"allowMigration"`
	AllowPreemption bool       `json:"allowPreemption"`
	MaxWaitMinutes  int        `json:"maxWaitMinutes"`
	Regions         []string   `json:"regions,omitempty"`
}

// BudgetPolicy caps spend. The hard fuse is separate from the warning.
type BudgetPolicy struct {
	MaxCredits       float64 `json:"maxCredits"`
	WarningThreshold float64 `json:"warningThreshold"`
	AutoStopAtLimit  bool    `json:"autoStopAtLimit"`
}

// SchedulePolicy captures deadline and service tier.
type SchedulePolicy struct {
	QOS      QOS        `json:"qos"`
	Deadline *time.Time `json:"deadline,omitempty"`
}

// Job is the logical submission. Attempts and transitions are owned by it so
// that the store can persist one aggregate atomically.
type Job struct {
	ID             string `json:"id"`
	ProjectID      string `json:"projectId"`
	TemplateID     string `json:"templateId"`
	SubmittedBy    string `json:"submittedBy"`
	DisplayName    string `json:"displayName"`
	Inputs         []InputRef
	Execution      Execution
	Resource       ResourcePolicy
	Budget         BudgetPolicy
	Scheduling     SchedulePolicy
	State          State
	StateChangedAt time.Time
	CreatedAt      time.Time
	QueueEnteredAt time.Time
	Attempts       []*Attempt
	Transitions    []Transition
	Claim          ClaimReport
	HoldCredits    float64
	SpentCredits   float64
	Estimate       CostEstimate
	// Progress is the simulated fraction of the full run, 0..1.
	Progress float64
	// SmokeProgress is the simulated fraction of the smoke test, 0..1.
	SmokeProgress float64
	// LastCheckpointProgress is the progress at the last simulated checkpoint.
	LastCheckpointProgress float64
	// RequestedHold is the budget reservation requested at submission.
	RequestedHold float64
	// LatestMessageKey is the i18n key of the headline shown on cards.
	LatestMessageKey string
	// CheckpointAt is the last simulated checkpoint time.
	CheckpointAt *time.Time
	// CompletedAt is set when the job reaches a terminal state.
	CompletedAt *time.Time
	// Labels carry lightweight UI metadata such as template category.
	Labels map[string]string
}

// CostEstimate is the frozen quote produced at submission time. The hold is
// derived from MaxCredits; the console shows the range and its assumptions.
type CostEstimate struct {
	GPU             GPUModel    `json:"gpu"`
	RuntimeMinutes  float64     `json:"runtimeMinutes"`
	DeployMinutes   float64     `json:"deployMinutes"`
	RatePerMinute   float64     `json:"ratePerMinute"`
	QOSMultiplier   float64     `json:"qosMultiplier"`
	ComputeCredits  float64     `json:"computeCredits"`
	OverheadCredits float64     `json:"overheadCredits"`
	TransferCredits float64     `json:"transferCredits"`
	TotalCredits    float64     `json:"totalCredits"`
	LowCredits      float64     `json:"lowCredits"`
	HighCredits     float64     `json:"highCredits"`
	WaitLowMinutes  int         `json:"waitLowMinutes"`
	WaitHighMinutes int         `json:"waitHighMinutes"`
	SuccessRate     float64     `json:"successRate"`
	FitsVRAM        bool        `json:"fitsVram"`
	Recommended     bool        `json:"recommended"`
	Fallback        bool        `json:"fallback"`
	Assumptions     []i18n.Text `json:"assumptions,omitempty"`
}

// Clone returns a deep copy suitable for handing to readers outside the store.
func (j *Job) Clone() *Job {
	if j == nil {
		return nil
	}
	clone := *j
	clone.Inputs = append([]InputRef(nil), j.Inputs...)
	clone.Resource.GPUPreference = append([]GPUModel(nil), j.Resource.GPUPreference...)
	clone.Resource.Regions = append([]string(nil), j.Resource.Regions...)
	clone.Attempts = make([]*Attempt, len(j.Attempts))
	for i, attempt := range j.Attempts {
		copied := *attempt
		clone.Attempts[i] = &copied
	}
	clone.Transitions = append([]Transition(nil), j.Transitions...)
	clone.Estimate.Assumptions = append([]i18n.Text(nil), j.Estimate.Assumptions...)
	clone.Claim.Rejections = append([]Rejection(nil), j.Claim.Rejections...)
	clone.Claim.CandidateGPUs = append([]GPUModel(nil), j.Claim.CandidateGPUs...)
	if j.Claim.NextRetryAt != nil {
		next := *j.Claim.NextRetryAt
		clone.Claim.NextRetryAt = &next
	}
	if j.Scheduling.Deadline != nil {
		deadline := *j.Scheduling.Deadline
		clone.Scheduling.Deadline = &deadline
	}
	if j.CheckpointAt != nil {
		at := *j.CheckpointAt
		clone.CheckpointAt = &at
	}
	if j.CompletedAt != nil {
		at := *j.CompletedAt
		clone.CompletedAt = &at
	}
	if j.Labels != nil {
		clone.Labels = make(map[string]string, len(j.Labels))
		for k, v := range j.Labels {
			clone.Labels[k] = v
		}
	}
	return &clone
}

// Preemptible reports whether the job may yield its GPU. Only explicitly
// opted-in jobs and the opportunistic tier qualify.
func (j *Job) Preemptible() bool {
	return j.Resource.AllowPreemption || j.Scheduling.QOS == QOSOpportunistic
}

// Checkpointable reports whether the job can resume without losing work.
func (j *Job) Checkpointable() bool {
	return j.Execution.CheckpointIntervalMins > 0
}

// CurrentAttempt returns the newest attempt, or nil before the first claim.
func (j *Job) CurrentAttempt() *Attempt {
	if len(j.Attempts) == 0 {
		return nil
	}
	return j.Attempts[len(j.Attempts)-1]
}

// TransitionInput describes one guarded state change.
type TransitionInput struct {
	To           State
	ReasonCode   string
	Actor        string
	At           time.Time
	SessionID    string
	AttemptID    string
	CreditEffect string
	MessageKey   string
}

// ApplyTransition validates and records a state change. It is the only way to
// mutate Job.State, which guarantees the audit trail is complete.
func (j *Job) ApplyTransition(in TransitionInput) error {
	if !j.State.CanTransitionTo(in.To) {
		return fmt.Errorf("domain: illegal transition %s -> %s (%s)", j.State, in.To, in.ReasonCode)
	}
	if in.At.IsZero() {
		return fmt.Errorf("domain: transition timestamp is required")
	}
	messageKey := "state." + string(in.To)
	if in.ReasonCode != "" {
		messageKey = "reason." + in.ReasonCode + ".message"
	}
	j.Transitions = append(j.Transitions, Transition{
		From:         j.State,
		To:           in.To,
		ReasonCode:   in.ReasonCode,
		Actor:        in.Actor,
		At:           in.At,
		SessionID:    in.SessionID,
		AttemptID:    in.AttemptID,
		CreditEffect: in.CreditEffect,
		MessageKey:   messageKey,
	})
	j.State = in.To
	j.StateChangedAt = in.At
	j.LatestMessageKey = messageKey
	if in.To == StateQueued {
		j.QueueEnteredAt = in.At
		j.CompletedAt = nil
	}
	if in.To.Terminal() {
		completed := in.At
		j.CompletedAt = &completed
	}
	return nil
}

// ClaimReport records the most recent scheduler attempt to obtain a GPU. It is
// what turns "pending" into an explanation.
type ClaimReport struct {
	Attempts       int         `json:"attempts"`
	BackoffStep    int         `json:"backoffStep"`
	LastReasonCode string      `json:"lastReasonCode,omitempty"`
	LastMessage    string      `json:"lastMessage,omitempty"`
	LastAction     string      `json:"lastAction,omitempty"`
	NextRetryAt    *time.Time  `json:"nextRetryAt,omitempty"`
	CandidateGPUs  []GPUModel  `json:"candidateGpus,omitempty"`
	Rejections     []Rejection `json:"rejections,omitempty"`
}

// Rejection is one classified provider refusal, kept for admin diagnosis.
type Rejection struct {
	GPU       GPUModel  `json:"gpu"`
	AccountID string    `json:"accountId"`
	Code      string    `json:"code"`
	Message   string    `json:"message"`
	Permanent bool      `json:"permanent"`
	At        time.Time `json:"at"`
}

// AttemptState is the lifecycle of one execution try.
type AttemptState string

const (
	AttemptAcquiring AttemptState = "ACQUIRING"
	AttemptLeased    AttemptState = "LEASED"
	AttemptBooting   AttemptState = "BOOTING"
	AttemptRunning   AttemptState = "RUNNING"
	AttemptSucceeded AttemptState = "SUCCEEDED"
	AttemptFailed    AttemptState = "FAILED"
	AttemptLost      AttemptState = "LOST"
	AttemptPreempted AttemptState = "PREEMPTED"
	AttemptCancelled AttemptState = "CANCELLED"
)

// Attempt is one real execution of a job on one GPU.
type Attempt struct {
	ID           string       `json:"id"`
	JobID        string       `json:"jobId"`
	Number       int          `json:"number"`
	GPU          GPUModel     `json:"gpu"`
	AccountID    string       `json:"accountId"`
	SessionID    string       `json:"sessionId"`
	FencingToken string       `json:"fencingToken"`
	State        AttemptState `json:"state"`
	StartedAt    *time.Time   `json:"startedAt,omitempty"`
	EndedAt      *time.Time   `json:"endedAt,omitempty"`
	Credits      float64      `json:"credits"`
	ExitReason   string       `json:"exitReason,omitempty"`
	// ProviderCostUnits mirrors the external account consumption for display.
	ProviderCostUnits float64 `json:"providerCostUnits"`
	// PlannedMinutes is the expected runtime on this GPU, used for progress.
	PlannedMinutes float64 `json:"plannedMinutes"`
	// DeployCharged marks the one-time deployment/transfer charge.
	DeployCharged bool `json:"deployCharged"`
}

// SessionState is the remote Colab runtime lifecycle.
type SessionState string

const (
	SessionRequested  SessionState = "REQUESTED"
	SessionAssigned   SessionState = "ASSIGNED"
	SessionBooting    SessionState = "BOOTING"
	SessionReady      SessionState = "READY"
	SessionBusy       SessionState = "BUSY"
	SessionIdle       SessionState = "IDLE"
	SessionStopping   SessionState = "STOPPING"
	SessionStopped    SessionState = "STOPPED"
	SessionOrphaned   SessionState = "ORPHANED"
	SessionRecovering SessionState = "RECOVERING"
)

// Session is a remote runtime instance. Every operation addresses it by the
// triple job_id + session_id + fencing_token, never by GPU name.
type Session struct {
	ID             string       `json:"id"`
	AccountID      string       `json:"accountId"`
	JobID          string       `json:"jobId"`
	AttemptID      string       `json:"attemptId"`
	GPU            GPUModel     `json:"gpu"`
	FencingToken   string       `json:"fencingToken"`
	State          SessionState `json:"state"`
	LeaseExpiresAt time.Time    `json:"leaseExpiresAt"`
	CreatedAt      time.Time    `json:"createdAt"`
	StartedAt      *time.Time   `json:"startedAt,omitempty"`
	EndedAt        *time.Time   `json:"endedAt,omitempty"`
	Region         string       `json:"region,omitempty"`
}

// Clone returns a deep copy of the session.
func (s *Session) Clone() *Session {
	if s == nil {
		return nil
	}
	clone := *s
	if s.StartedAt != nil {
		at := *s.StartedAt
		clone.StartedAt = &at
	}
	if s.EndedAt != nil {
		at := *s.EndedAt
		clone.EndedAt = &at
	}
	return &clone
}

// Confirmed reports whether a lease was confirmed by starting the session.
func (s *Session) Confirmed() bool {
	switch s.State {
	case SessionBooting, SessionReady, SessionBusy, SessionIdle:
		return true
	}
	return false
}
