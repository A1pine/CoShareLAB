package scheduler

import (
	"context"
	"fmt"
	"math/rand"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/provider"
)

// ClaimResult is the outcome of one claim attempt. The app applies it to the
// job, the store and the ledger; the scheduler never mutates them.
type ClaimResult struct {
	JobID      string
	Attempt    *domain.Attempt
	Session    *domain.Session
	Acquired   provider.AcquiredSession
	Candidates []domain.GPUModel
	Rejections []domain.Rejection
	Class      provider.FailureClass
	Error      error
	Attempts   int
}

// OK reports whether a GPU was granted.
func (r ClaimResult) OK() bool { return r.Session != nil && r.Error == nil }

// Ref builds the fenced provider reference for the granted session.
func (r ClaimResult) Ref() provider.SessionRef {
	if r.Session == nil {
		return provider.SessionRef{}
	}
	return provider.SessionRef{
		JobID:        r.Session.JobID,
		AttemptID:    r.Session.AttemptID,
		AccountID:    r.Session.AccountID,
		SessionID:    r.Session.ID,
		FencingToken: r.Session.FencingToken,
	}
}

// Claim walks the candidate list in preference order and asks the provider for
// a GPU. Every refusal is classified and retained so the queue can explain
// why the job is still pending.
func (e *Engine) Claim(ctx context.Context, job *domain.Job, project *domain.Project) ClaimResult {
	result := ClaimResult{JobID: job.ID}
	if e.provider == nil {
		result.Error = fmt.Errorf("scheduler: provider is not configured")
		result.Class = provider.FailureUnknown
		return result
	}
	inventory, err := e.provider.Inventory(ctx)
	if err != nil {
		result.Error = err
		result.Class = provider.FailureUnknown
		return result
	}
	all, available := e.candidates(job, project, inventory.Stock)
	result.Candidates = all

	now := e.clock()
	var lastErr error
	var balanceErr error
	for _, model := range available {
		if inventory.Stock[model] <= 0 {
			continue
		}
		result.Attempts++
		attemptID := domain.NewID("att")
		fencing := domain.NewID("fen")
		req := provider.AcquireRequest{
			JobID:          job.ID,
			AttemptID:      attemptID,
			FencingToken:   fencing,
			IdempotencyKey: fmt.Sprintf("%s/%s", job.ID, attemptID),
			GPU:            model,
			MinVRAMGB:      job.Resource.MinVRAMGB,
			Regions:        job.Resource.Regions,
			LeaseTTL:       e.leaseTTL,
		}
		acquired, err := e.provider.Acquire(ctx, req)
		if err == nil {
			number := len(job.Attempts) + 1
			result.Acquired = acquired
			result.Session = &domain.Session{
				ID: acquired.SessionID, AccountID: acquired.AccountID, JobID: job.ID,
				AttemptID: attemptID, GPU: acquired.GPU, FencingToken: fencing,
				State: domain.SessionAssigned, LeaseExpiresAt: acquired.ExpiresAt,
				CreatedAt: now, Region: acquired.Region,
			}
			result.Attempt = &domain.Attempt{
				ID: attemptID, JobID: job.ID, Number: number, GPU: acquired.GPU,
				AccountID: acquired.AccountID, SessionID: acquired.SessionID,
				FencingToken: fencing, State: domain.AttemptLeased,
				ProviderCostUnits: acquired.ProviderCostUnits,
			}
			return result
		}

		class := provider.Classify(err)
		rejection := domain.Rejection{
			GPU: model, Code: string(class), Message: err.Error(), At: now,
			Permanent: class == provider.FailureIneligible || class == provider.FailureQuota,
		}
		if providerErr, ok := err.(*provider.Error); ok {
			rejection.AccountID = providerErr.AccountID
			if class == provider.FailureConflict || class == provider.FailureIneligible {
				rejection.Permanent = class == provider.FailureIneligible
			}
		}
		result.Rejections = append(result.Rejections, rejection)
		lastErr = err
		if class == provider.FailureBalance && balanceErr == nil {
			balanceErr = err
		}
	}

	switch {
	case balanceErr != nil:
		result.Error = balanceErr
	case lastErr != nil:
		result.Error = lastErr
	case len(all) == 0:
		var model domain.GPUModel
		if len(job.Resource.GPUPreference) > 0 {
			model = job.Resource.GPUPreference[0]
		}
		result.Error = &provider.Error{Class: provider.FailureIneligible, GPU: model,
			Message: "no candidate GPU satisfies the resource policy"}
	default:
		result.Error = &provider.Error{Class: provider.FailureInventory,
			Message: "all candidates are temporarily out of stock"}
	}
	result.Class = provider.Classify(result.Error)
	return result
}

// ReleaseSession stops a remote runtime through its fenced reference.
func (e *Engine) ReleaseSession(ctx context.Context, session *domain.Session) error {
	if session == nil {
		return nil
	}
	return e.provider.Stop(ctx, provider.SessionRef{
		JobID: session.JobID, AttemptID: session.AttemptID, AccountID: session.AccountID,
		SessionID: session.ID, FencingToken: session.FencingToken,
	})
}

// Backoff applies the engine's jitter source to the retry schedule.
func (e *Engine) Backoff(step int) time.Duration { return Backoff(step, e.rng) }

// Backoff returns the adaptive retry delay from the design document:
// 0, 15 s, 30 s, 60 s, 120 s, then 120 s with +/-20% jitter.
func Backoff(step int, rng *rand.Rand) time.Duration {
	steps := []time.Duration{0, 15 * time.Second, 30 * time.Second, 60 * time.Second, 120 * time.Second}
	if step < 0 {
		step = 0
	}
	if step < len(steps) {
		return steps[step]
	}
	base := 120 * time.Second
	if rng == nil {
		return base
	}
	jitter := 0.8 + 0.4*rng.Float64()
	return time.Duration(float64(base) * jitter)
}
