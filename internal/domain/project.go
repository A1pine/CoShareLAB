package domain

import "time"

// Role is a project membership role.
type Role string

const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// Member binds a user to a project with a role.
type Member struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
	Role   Role   `json:"role"`
}

// Visibility controls who can discover and use a project.
type Visibility string

const (
	VisibilityPrivate Visibility = "private"
	VisibilityPublic  Visibility = "public"
)

// Project is the boundary for credits, data, concurrency and permissions.
type Project struct {
	ID               string     `json:"id"`
	Description      string     `json:"description,omitempty"`
	Visibility       Visibility `json:"visibility"`
	TenantID         string     `json:"tenantId"`
	Name             string     `json:"name"`
	OwnerID          string     `json:"ownerId"`
	Members          []Member   `json:"members"`
	DailyCreditLimit float64    `json:"dailyCreditLimit"`
	ConcurrencyLimit int        `json:"concurrencyLimit"`
	AllowedGPUs      []GPUModel `json:"allowedGpus"`
	DefaultQOS       QOS        `json:"defaultQos"`
	RetentionDays    int        `json:"retentionDays"`
	CreatedAt        time.Time  `json:"createdAt"`
}

// AllowsGPU reports whether the project whitelist admits a model. An empty
// allow-list means "everything the catalog offers".
func (p *Project) AllowsGPU(model GPUModel) bool {
	if len(p.AllowedGPUs) == 0 {
		return true
	}
	for _, allowed := range p.AllowedGPUs {
		if allowed == model {
			return true
		}
	}
	return false
}

// Clone returns a deep copy of the project.
func (p *Project) Clone() *Project {
	if p == nil {
		return nil
	}
	clone := *p
	clone.Members = append([]Member(nil), p.Members...)
	clone.AllowedGPUs = append([]GPUModel(nil), p.AllowedGPUs...)
	return &clone
}

// Event is one control-plane fact, used by the SSE stream and the audit log.
type Event struct {
	ID         string         `json:"id"`
	Type       string         `json:"type"`
	At         time.Time      `json:"at"`
	JobID      string         `json:"jobId,omitempty"`
	ProjectID  string         `json:"projectId,omitempty"`
	MessageKey string         `json:"messageKey,omitempty"`
	Data       map[string]any `json:"data,omitempty"`
}

// UsagePoint is one settled consumption record, used by fair-share.
type UsagePoint struct {
	UserID    string    `json:"userId"`
	ProjectID string    `json:"projectId"`
	JobID     string    `json:"jobId"`
	Credits   float64   `json:"credits"`
	At        time.Time `json:"at"`
}

// Event type constants, matching the design document's event bus.
const (
	EventJobCreated         = "job.created"
	EventJobValidated       = "job.validated"
	EventJobQueued          = "job.queued"
	EventJobPriorityChanged = "job.priority.changed"
	EventJobClaimStarted    = "job.claim.started"
	EventJobClaimFailed     = "job.claim.failed"
	EventJobClaimSucceeded  = "job.claim.succeeded"
	EventSessionAssigned    = "session.assigned"
	EventSessionReady       = "session.ready"
	EventSmokeTestStarted   = "smoke_test.started"
	EventSmokeTestPassed    = "smoke_test.passed"
	EventJobRunning         = "job.running"
	EventJobCheckpointed    = "job.checkpointed"
	EventJobSucceeded       = "job.succeeded"
	EventJobFailed          = "job.failed"
	EventJobCancelled       = "job.cancelled"
	EventJobPreempted       = "job.preempted"
	EventJobRequeued        = "job.requeued"
	EventBudgetWarning      = "budget.warning"
	EventBudgetStopped      = "budget.stopped"
	EventLeaseExpired       = "session.lease_expired"
	EventOrphanReaped       = "session.orphan_reaped"
)
