package app

import (
	"context"
	"fmt"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/i18n"
	"github.com/cosharelab/cosharelab/internal/priority"
	"github.com/cosharelab/cosharelab/internal/provider"
	"github.com/cosharelab/cosharelab/internal/scheduler"
)

// ActionPayload carries optional arguments for a job action.
type ActionPayload struct {
	GPUs []domain.GPUModel `json:"gpus,omitempty"`
}

// Act applies a user or admin action to a job. Every action is fenced through
// the current session so it cannot affect another job on the same GPU.
func (s *Service) Act(ctx context.Context, jobID, action, actor string, payload ActionPayload, locales ...i18n.Locale) (*JobView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	locale := s.locale(locales)

	job, ok := s.repo.Job(jobID)
	if !ok {
		return nil, ErrNotFound
	}
	if actor == "" {
		actor = "user_demo"
	}
	now := s.now()
	var err error

	switch action {
	case "cancel":
		err = s.cancelLocked(ctx, job, actor, now)
	case "retry":
		err = s.retryLocked(job, actor, now)
	case "expand-gpu":
		err = s.expandGPULocked(job, actor, now, payload.GPUs)
	case "enable-fallback":
		err = s.setPolicyLocked(job, actor, now, "fallback", true)
	case "enable-migration":
		err = s.setPolicyLocked(job, actor, now, "migration", true)
	case "checkpoint":
		err = s.checkpointLocked(ctx, job, actor, now)
	case "preempt":
		err = s.preemptLocked(ctx, job, actor, now)
	default:
		return nil, &ValidationError{Code: "action_unknown"}
	}
	if err != nil {
		return nil, err
	}
	if err := s.repo.SaveJob(job); err != nil {
		return nil, err
	}
	return s.jobViewLocked(job, now, locale)
}

func (s *Service) cancelLocked(ctx context.Context, job *domain.Job, actor string, now time.Time) error {
	if job.State.Terminal() {
		return &ValidationError{Code: "already_finished"}
	}
	if !job.State.CanTransitionTo(domain.StateCancelled) {
		return &ValidationError{Code: "cancel_not_allowed"}
	}
	s.stopJobSession(ctx, job)
	if attempt := job.CurrentAttempt(); attempt != nil {
		if attempt.EndedAt == nil {
			ended := now
			attempt.EndedAt = &ended
			attempt.ExitReason = domain.ReasonCancelled
			if attempt.State != domain.AttemptSucceeded {
				attempt.State = domain.AttemptCancelled
			}
		}
	}
	released := s.releaseHold(job, "ledger.release.cancel")
	if err := job.ApplyTransition(domain.TransitionInput{
		To: domain.StateCancelled, ReasonCode: domain.ReasonCancelled, Actor: actor, At: now,
		CreditEffect: fmt.Sprintf("released %.3f", released),
	}); err != nil {
		return err
	}
	s.emit(domain.EventJobCancelled, job, actor, "event.job.cancelled", map[string]any{
		"released": released,
	})
	return nil
}

func (s *Service) retryLocked(job *domain.Job, actor string, now time.Time) error {
	if job.State == domain.StateQueued || job.State == domain.StateWaitingBudget ||
		job.State == domain.StateClaiming {
		return &ValidationError{Code: "already_queued"}
	}
	if !job.State.CanTransitionTo(domain.StateQueued) {
		return &ValidationError{Code: "retry_not_allowed"}
	}
	job.Progress = 0
	job.SmokeProgress = 0
	job.LastCheckpointProgress = 0
	job.Claim = domain.ClaimReport{}
	if err := job.ApplyTransition(domain.TransitionInput{
		To: domain.StateQueued, ReasonCode: domain.ReasonRetryRequested, Actor: actor, At: now,
	}); err != nil {
		return err
	}
	if job.HoldCredits <= 0 {
		amount := job.RequestedHold
		if amount <= 0 {
			amount = job.Estimate.TotalCredits
		}
		if job.Budget.MaxCredits > 0 && amount > job.Budget.MaxCredits {
			amount = job.Budget.MaxCredits
		}
		if _, err := s.ledger.Hold(job.ProjectID, job.ID, amount, "ledger.hold.retry", now); err != nil {
			job.Claim.LastReasonCode = domain.ReasonBudgetInsufficient
			job.Claim.LastAction = "reason.insufficient_credits.action"
			job.Claim.NextRetryAt = timePtr(now.Add(30 * time.Second))
			if err := job.ApplyTransition(domain.TransitionInput{
				To: domain.StateWaitingBudget, ReasonCode: domain.ReasonBudgetInsufficient,
				Actor: s.actor, At: now,
			}); err != nil {
				return err
			}
			s.emit(domain.EventJobRequeued, job, actor, "reason.insufficient_credits.message", nil)
			return nil
		}
		job.HoldCredits = amount
	}
	s.emit(domain.EventJobRequeued, job, actor, "event.job.requeued", nil)
	return nil
}

func (s *Service) expandGPULocked(job *domain.Job, actor string, now time.Time, models []domain.GPUModel) error {
	if job.State.Terminal() {
		return &ValidationError{Code: "already_finished"}
	}
	// Expanding candidates can raise the reservation. Only allow it before the
	// first successful claim so the hold, spend and attempt history stay
	// consistent; otherwise the job would run on a costlier GPU while holding
	// credits reserved for a cheaper one.
	if job.State != domain.StateQueued || len(job.Attempts) > 0 || job.SpentCredits > 0 {
		return &ValidationError{Code: "expand_not_allowed", Field: "gpus"}
	}
	candidates := append([]domain.GPUModel(nil), job.Resource.GPUPreference...)
	if len(models) == 0 {
		for _, spec := range s.catalog.GPUs() {
			candidates = append(candidates, spec.Model)
		}
	} else {
		candidates = append(candidates, models...)
	}
	normalized, err := s.catalog.NormalizeGPUs(candidates)
	if err != nil {
		return &ValidationError{Code: "gpu_invalid", Field: "gpus"}
	}
	resource := job.Resource
	resource.GPUPreference = normalized
	resource.AllowFallback = true
	hold, primary, err := s.recomputeHold(job, resource, normalized)
	if err != nil {
		return err
	}
	// Recompute the reservation before mutating the job. The current hold is
	// still outstanding for a fresh queued job, so only the difference is held.
	delta := round3(hold - job.HoldCredits)
	if delta > 0 {
		if _, err := s.ledger.Hold(job.ProjectID, job.ID, delta, "ledger.hold.expand", now); err != nil {
			return &ValidationError{Code: "expand_insufficient", Field: "gpus"}
		}
		job.HoldCredits = round3(job.HoldCredits + delta)
	}
	if hold > job.RequestedHold {
		job.RequestedHold = hold
	}
	job.Estimate = primary
	job.Resource = resource
	job.Claim.NextRetryAt = nil
	job.Claim.LastReasonCode = ""
	job.Claim.BackoffStep = 0
	s.emit(domain.EventJobPriorityChanged, job, actor, "event.job.priority.changed", map[string]any{
		"candidates": normalized,
	})
	return nil
}

// recomputeHold prices an expanded GPU candidate set for a queued job. It
// mirrors prepare's hold calculation without re-running request validation, so
// a policy change is priced consistently with the original submission.
func (s *Service) recomputeHold(job *domain.Job, resource domain.ResourcePolicy, candidates []domain.GPUModel) (float64, domain.CostEstimate, error) {
	template, ok := s.catalog.Template(job.TemplateID)
	if !ok {
		return 0, domain.CostEstimate{}, &ValidationError{Code: "template_unknown", Field: "templateId"}
	}
	project, ok := s.repo.Project(job.ProjectID)
	if !ok {
		return 0, domain.CostEstimate{}, ErrNotFound
	}
	all := append([]domain.GPUModel(nil), candidates...)
	if resource.AllowFallback {
		for _, fallback := range []domain.GPUModel{domain.GPUT4, domain.GPUL4} {
			if !containsGPU(all, fallback) {
				all = append(all, fallback)
			}
		}
	}
	estimates := make([]domain.CostEstimate, 0, len(all))
	for _, model := range all {
		if !project.AllowsGPU(model) {
			continue
		}
		estimate, err := s.catalog.Estimate(template, model, job.Scheduling.QOS,
			job.Execution.MaxRuntimeMinutes, resource.MinVRAMGB)
		if err != nil {
			continue
		}
		estimates = append(estimates, estimate)
	}
	if len(estimates) == 0 {
		return 0, domain.CostEstimate{}, &ValidationError{Code: "no_candidate", Field: "gpus"}
	}
	prep := prepared{
		project: project, template: template, resource: resource, execution: job.Execution,
		budget: job.Budget, scheduling: job.Scheduling, estimates: estimates,
		primary: choosePrimary(estimates),
	}
	return s.requestedHold(prep), prep.primary, nil
}

func (s *Service) setPolicyLocked(job *domain.Job, actor string, now time.Time, policy string, value bool) error {
	if job.State.Terminal() {
		return &ValidationError{Code: "already_finished"}
	}
	switch policy {
	case "fallback":
		job.Resource.AllowFallback = value
		if value && !containsGPU(job.Resource.GPUPreference, domain.GPUT4) {
			job.Resource.GPUPreference = append(job.Resource.GPUPreference, domain.GPUT4)
		}
		s.emit(domain.EventJobPriorityChanged, job, actor, "reason.fallback_enabled.message", nil)
	case "migration":
		job.Resource.AllowMigration = value
		s.emit(domain.EventJobPriorityChanged, job, actor, "reason.migration_enabled.message", nil)
	}
	job.Claim.NextRetryAt = nil
	job.Claim.LastReasonCode = ""
	return nil
}

func (s *Service) checkpointLocked(ctx context.Context, job *domain.Job, actor string, now time.Time) error {
	if job.State != domain.StateRunning {
		return &ValidationError{Code: "checkpoint_not_allowed"}
	}
	session, _ := s.findSession(job.ID)
	if session == nil {
		return &ValidationError{Code: "session_missing"}
	}
	if err := s.provider.Checkpoint(ctx, sessionRef(session)); err != nil {
		return &ValidationError{Code: "checkpoint_failed"}
	}
	if err := job.ApplyTransition(domain.TransitionInput{
		To: domain.StateCheckpointing, ReasonCode: domain.ReasonCheckpointed, Actor: actor, At: now,
	}); err != nil {
		return err
	}
	if err := job.ApplyTransition(domain.TransitionInput{
		To: domain.StateRunning, ReasonCode: domain.ReasonCheckpointDone, Actor: actor, At: now,
	}); err != nil {
		return err
	}
	job.CheckpointAt = timePtr(now)
	job.LastCheckpointProgress = job.Progress
	s.emit(domain.EventJobCheckpointed, job, actor, "event.job.checkpointed", nil)
	return nil
}

func (s *Service) preemptLocked(ctx context.Context, job *domain.Job, actor string, now time.Time) error {
	if job.State != domain.StateRunning {
		return &ValidationError{Code: "preempt_not_allowed"}
	}
	if !job.Preemptible() {
		return &ValidationError{Code: "not_preemptible"}
	}
	if job.Checkpointable() {
		if session, _ := s.findSession(job.ID); session != nil {
			_ = s.provider.Checkpoint(ctx, sessionRef(session))
		}
		job.CheckpointAt = timePtr(now)
		job.LastCheckpointProgress = job.Progress
	}
	s.stopJobSession(ctx, job)
	if attempt := job.CurrentAttempt(); attempt != nil && attempt.EndedAt == nil {
		ended := now
		attempt.EndedAt = &ended
		attempt.State = domain.AttemptPreempted
		attempt.ExitReason = domain.ReasonPreempted
	}
	if err := job.ApplyTransition(domain.TransitionInput{
		To: domain.StatePreempted, ReasonCode: domain.ReasonPreempted, Actor: actor, At: now,
	}); err != nil {
		return err
	}
	if err := job.ApplyTransition(domain.TransitionInput{
		To: domain.StateQueued, ReasonCode: domain.ReasonPreempted, Actor: s.actor, At: now,
	}); err != nil {
		return err
	}
	job.Claim.NextRetryAt = timePtr(now.Add(5 * time.Second))
	s.emit(domain.EventJobPreempted, job, actor, "event.job.preempted", nil)
	return nil
}

// ---- Tick phases -------------------------------------------------------

// reapOrphans releases any remote session that no longer belongs to an active
// job. This is the control-plane safety net for crashes and stale workers.
func (s *Service) reapOrphans(ctx context.Context) error {
	for _, session := range s.repo.Sessions() {
		job, ok := s.repo.Job(session.JobID)
		active := ok && (job.State.OccupiesResources() || job.State == domain.StateOffered)
		if active {
			continue
		}
		_ = s.provider.Stop(ctx, sessionRef(session))
		_ = s.repo.DeleteSession(session.ID)
		s.emit(domain.EventOrphanReaped, job, s.actor, "reason.orphan_reaped.message", map[string]any{
			"sessionId": session.ID, "gpu": session.GPU,
		})
	}
	return nil
}

func (s *Service) resumeWaitingBudget(now time.Time, report *TickReport) error {
	for _, job := range s.repo.Jobs() {
		if job.State != domain.StateWaitingBudget {
			continue
		}
		if job.Claim.NextRetryAt != nil && now.Before(*job.Claim.NextRetryAt) {
			continue
		}
		amount := job.RequestedHold
		if amount <= 0 {
			amount = job.Estimate.TotalCredits
		}
		if job.Budget.MaxCredits > 0 && amount > job.Budget.MaxCredits {
			amount = job.Budget.MaxCredits
		}
		if amount <= 0 {
			continue
		}
		if _, err := s.ledger.Hold(job.ProjectID, job.ID, amount, "ledger.hold.resume", now); err != nil {
			job.Claim.LastReasonCode = domain.ReasonBudgetInsufficient
			job.Claim.LastAction = "reason.insufficient_credits.action"
			job.Claim.NextRetryAt = timePtr(now.Add(30 * time.Second))
			if saveErr := s.repo.SaveJob(job); saveErr != nil {
				return saveErr
			}
			continue
		}
		job.HoldCredits += amount
		if err := job.ApplyTransition(domain.TransitionInput{
			To: domain.StateQueued, ReasonCode: domain.ReasonBudgetHeld, Actor: s.actor, At: now,
			CreditEffect: fmt.Sprintf("reserved %.3f", amount),
		}); err != nil {
			return err
		}
		if err := s.repo.SaveJob(job); err != nil {
			return err
		}
		s.emit(domain.EventJobQueued, job, s.actor, "event.job.queued", nil)
		report.Queued++
	}
	return nil
}

func (s *Service) settleLeases(ctx context.Context, now time.Time, report *TickReport) error {
	for _, job := range s.repo.Jobs() {
		if job.State != domain.StateOffered {
			continue
		}
		session, _ := s.findSession(job.ID)
		if session == nil {
			job.Claim.LastReasonCode = domain.ReasonLeaseExpired
			if err := job.ApplyTransition(domain.TransitionInput{
				To: domain.StateQueued, ReasonCode: domain.ReasonLeaseExpired, Actor: s.actor, At: now,
			}); err != nil {
				return err
			}
			if err := s.repo.SaveJob(job); err != nil {
				return err
			}
			continue
		}
		if now.Before(session.LeaseExpiresAt) {
			ref := sessionRef(session)
			if err := s.provider.Confirm(ctx, ref); err != nil {
				s.handleConfirmFailure(ctx, job, session, err, now, report)
				continue
			}
			if attempt := job.CurrentAttempt(); attempt != nil {
				attempt.State = domain.AttemptBooting
			}
			session.State = domain.SessionReady
			session.StartedAt = timePtr(now)
			if err := job.ApplyTransition(domain.TransitionInput{
				To: domain.StateStarting, ReasonCode: domain.ReasonSessionReady,
				Actor: s.actor, At: now, SessionID: session.ID, AttemptID: session.AttemptID,
			}); err != nil {
				return err
			}
			if err := s.repo.SaveSession(session); err != nil {
				return err
			}
			if err := s.repo.SaveJob(job); err != nil {
				return err
			}
			s.emit(domain.EventSessionReady, job, s.actor, "event.session.ready", nil)
			continue
		}

		// Lease expired: release the GPU and retry later.
		_ = s.provider.Stop(ctx, sessionRef(session))
		_ = s.repo.DeleteSession(session.ID)
		if attempt := job.CurrentAttempt(); attempt != nil {
			ended := now
			attempt.EndedAt = &ended
			attempt.State = domain.AttemptLost
			attempt.ExitReason = domain.ReasonLeaseExpired
		}
		job.Claim.BackoffStep++
		job.Claim.NextRetryAt = timePtr(now.Add(s.engine.Backoff(job.Claim.BackoffStep)))
		job.Claim.LastReasonCode = domain.ReasonLeaseExpired
		if err := job.ApplyTransition(domain.TransitionInput{
			To: domain.StateQueued, ReasonCode: domain.ReasonLeaseExpired, Actor: s.actor, At: now,
		}); err != nil {
			return err
		}
		if err := s.repo.SaveJob(job); err != nil {
			return err
		}
		s.emit(domain.EventLeaseExpired, job, s.actor, "event.session.lease_expired", nil)
		report.Expired++
	}
	return nil
}

func (s *Service) handleConfirmFailure(ctx context.Context, job *domain.Job, session *domain.Session, err error, now time.Time, report *TickReport) {
	class := provider.Classify(err)
	_ = s.provider.Stop(ctx, sessionRef(session))
	_ = s.repo.DeleteSession(session.ID)
	if attempt := job.CurrentAttempt(); attempt != nil {
		ended := now
		attempt.EndedAt = &ended
		attempt.State = domain.AttemptLost
		attempt.ExitReason = string(class)
	}
	reason := domain.ReasonReclaimed
	if class == provider.FailureTimeout || class == provider.FailureFenced {
		reason = domain.ReasonLeaseExpired
	}
	job.Claim.BackoffStep++
	job.Claim.NextRetryAt = timePtr(now.Add(s.engine.Backoff(job.Claim.BackoffStep)))
	job.Claim.LastReasonCode = reason
	if applyErr := job.ApplyTransition(domain.TransitionInput{
		To: domain.StateQueued, ReasonCode: reason, Actor: s.actor, At: now,
	}); applyErr == nil {
		_ = s.repo.SaveJob(job)
	}
	s.emit(domain.EventJobClaimFailed, job, s.actor, "event.job.claim.failed", nil)
	report.Expired++
}

func (s *Service) advanceActive(ctx context.Context, now time.Time, report *TickReport) error {
	for _, job := range s.repo.Jobs() {
		switch job.State {
		case domain.StateStarting:
			if err := job.ApplyTransition(domain.TransitionInput{
				To: domain.StateSmokeTest, ReasonCode: domain.ReasonSmokeStarted, Actor: s.actor, At: now,
			}); err != nil {
				return err
			}
			if err := s.repo.SaveJob(job); err != nil {
				return err
			}
			s.emit(domain.EventSmokeTestStarted, job, s.actor, "event.smoke_test.started", nil)

		case domain.StateSmokeTest:
			if attempt := job.CurrentAttempt(); attempt != nil {
				attempt.State = domain.AttemptRunning
			}
			if session, _ := s.findSession(job.ID); session != nil {
				session.State = domain.SessionBusy
				_ = s.repo.SaveSession(session)
			}
			if err := job.ApplyTransition(domain.TransitionInput{
				To: domain.StateRunning, ReasonCode: domain.ReasonSmokePassed, Actor: s.actor, At: now,
			}); err != nil {
				return err
			}
			job.Progress = 0
			if err := s.repo.SaveJob(job); err != nil {
				return err
			}
			s.emit(domain.EventJobRunning, job, s.actor, "event.job.running", nil)

		case domain.StateRunning:
			if err := s.runStep(ctx, job, now, report); err != nil {
				return err
			}

		case domain.StateFinalizing:
			if err := s.finalizeSuccess(ctx, job, now, report); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) runStep(ctx context.Context, job *domain.Job, now time.Time, report *TickReport) error {
	attempt := job.CurrentAttempt()
	if attempt == nil {
		return s.failJob(ctx, job, attempt, domain.ReasonValidationFailed, "attempt missing", now, report)
	}
	session, _ := s.findSession(job.ID)
	if session == nil {
		return s.failJob(ctx, job, attempt, domain.ReasonReclaimed, "remote session vanished", now, report)
	}
	spec, ok := s.catalog.GPU(attempt.GPU)
	if !ok {
		return s.failJob(ctx, job, attempt, domain.ReasonValidationFailed, "unknown gpu model", now, report)
	}
	template, _ := s.catalog.Template(job.TemplateID)
	profile := s.catalog.QOSProfile(job.Scheduling.QOS)
	rate := spec.RatePerMinute * profile.Multiplier

	if !attempt.DeployCharged {
		charge := rate*template.DeployMinutes + 0.05
		s.chargeJob(job, attempt, charge)
		attempt.DeployCharged = true
	}

	planned := attempt.PlannedMinutes
	if planned <= 0 {
		planned = job.Estimate.RuntimeMinutes
	}
	if planned <= 0 {
		planned = float64(job.Execution.MaxRuntimeMinutes)
	}
	if planned <= 0 {
		planned = 1
	}

	advance := s.step.Minutes()
	if remaining := planned * (1 - job.Progress); advance > remaining {
		advance = remaining
	}
	if advance < 0 {
		advance = 0
	}
	charge := rate * advance
	s.chargeJob(job, attempt, charge)

	job.Progress = clamp01(job.Progress + advance/planned)
	job.SmokeProgress = 1

	if job.Checkpointable() && job.Progress < 1 {
		intervalFraction := float64(job.Execution.CheckpointIntervalMins) / planned
		if intervalFraction > 0 && job.Progress-job.LastCheckpointProgress >= intervalFraction {
			if err := s.provider.Checkpoint(ctx, sessionRef(session)); err == nil {
				_ = job.ApplyTransition(domain.TransitionInput{
					To: domain.StateCheckpointing, ReasonCode: domain.ReasonCheckpointed, Actor: s.actor, At: now,
					SessionID: session.ID, AttemptID: attempt.ID,
				})
				_ = job.ApplyTransition(domain.TransitionInput{
					To: domain.StateRunning, ReasonCode: domain.ReasonCheckpointDone, Actor: s.actor, At: now,
					SessionID: session.ID, AttemptID: attempt.ID,
				})
				job.CheckpointAt = timePtr(now)
				job.LastCheckpointProgress = job.Progress
				s.emit(domain.EventJobCheckpointed, job, s.actor, "event.job.checkpointed", nil)
			}
		}
	}

	if job.Budget.MaxCredits > 0 && job.SpentCredits >= job.Budget.MaxCredits*job.Budget.WarningThreshold &&
		job.Labels["budget_warned"] != "true" {
		if job.Labels == nil {
			job.Labels = map[string]string{}
		}
		job.Labels["budget_warned"] = "true"
		s.emit(domain.EventBudgetWarning, job, s.actor, "event.budget.warning", nil)
	}

	if job.Progress >= 1 {
		if err := job.ApplyTransition(domain.TransitionInput{
			To: domain.StateFinalizing, ReasonCode: domain.ReasonFinalizing, Actor: s.actor, At: now,
			SessionID: session.ID, AttemptID: attempt.ID,
		}); err != nil {
			return err
		}
		return s.finalizeSuccess(ctx, job, now, report)
	}

	// MaxCredits is a hard cap regardless of the legacy autoStopAtLimit flag.
	if job.Budget.MaxCredits > 0 && job.SpentCredits >= job.Budget.MaxCredits-1e-9 {
		return s.failJob(ctx, job, attempt, domain.ReasonBudgetHardStop,
			"hard budget limit reached", now, report)
	}

	if err := s.repo.SaveJob(job); err != nil {
		return err
	}
	return s.repo.SaveSession(session)
}

func (s *Service) finalizeSuccess(ctx context.Context, job *domain.Job, now time.Time, report *TickReport) error {
	if job.State == domain.StateRunning {
		if err := job.ApplyTransition(domain.TransitionInput{
			To: domain.StateFinalizing, ReasonCode: domain.ReasonFinalizing, Actor: s.actor, At: now,
		}); err != nil {
			return err
		}
	}
	s.stopJobSession(ctx, job)
	if attempt := job.CurrentAttempt(); attempt != nil {
		ended := now
		attempt.EndedAt = &ended
		attempt.State = domain.AttemptSucceeded
		attempt.ExitReason = "completed"
	}
	released := s.releaseHold(job, "ledger.release.complete")
	if err := job.ApplyTransition(domain.TransitionInput{
		To: domain.StateSucceeded, ReasonCode: domain.ReasonFinalized, Actor: s.actor, At: now,
		CreditEffect: fmt.Sprintf("released %.3f", released),
	}); err != nil {
		return err
	}
	job.Progress = 1
	if err := s.repo.SaveJob(job); err != nil {
		return err
	}
	s.repo.AddUsage(domain.UsagePoint{
		UserID: job.SubmittedBy, ProjectID: job.ProjectID, JobID: job.ID,
		Credits: job.SpentCredits, At: now,
	})
	s.emit(domain.EventJobSucceeded, job, s.actor, "event.job.succeeded", map[string]any{
		"spent": job.SpentCredits, "released": released,
	})
	report.Completed++
	return nil
}

func (s *Service) failJob(ctx context.Context, job *domain.Job, attempt *domain.Attempt, reason, message string, now time.Time, report *TickReport) error {
	s.stopJobSession(ctx, job)
	if attempt != nil && attempt.EndedAt == nil {
		ended := now
		attempt.EndedAt = &ended
		attempt.State = domain.AttemptFailed
		attempt.ExitReason = reason
	}
	released := s.releaseHold(job, "ledger.release.failed")
	if err := job.ApplyTransition(domain.TransitionInput{
		To: domain.StateFailed, ReasonCode: reason, Actor: s.actor, At: now,
		CreditEffect: fmt.Sprintf("released %.3f", released),
	}); err != nil {
		return err
	}
	if err := s.repo.SaveJob(job); err != nil {
		return err
	}
	s.emit(domain.EventJobFailed, job, s.actor, "reason."+reason+".message", nil)
	report.Failed++
	return nil
}

func (s *Service) claimQueued(ctx context.Context, now time.Time, report *TickReport) error {
	inventory, err := s.provider.Inventory(ctx)
	if err != nil {
		return err
	}
	jobs := s.repo.Jobs()
	projects := make(map[string]*domain.Project)
	for _, job := range jobs {
		if _, ok := projects[job.ProjectID]; !ok {
			if project, ok := s.repo.Project(job.ProjectID); ok {
				projects[job.ProjectID] = project
			}
		}
	}
	plans := s.engine.Plan(scheduler.PlanRequest{
		Jobs: jobs, Projects: projects, Stock: inventory.Stock,
		Usage: s.usageByUser(jobs, now), Now: now,
	})

	active := make(map[string]int)
	for _, job := range jobs {
		if job.State.OccupiesResources() {
			active[job.ProjectID]++
		}
	}

	claims := 0
	for _, plan := range plans {
		if claims >= s.engine.MaxClaimsPerTick() {
			break
		}
		job := plan.Job
		if job.State != domain.StateQueued {
			continue
		}
		if job.Claim.NextRetryAt != nil && now.Before(*job.Claim.NextRetryAt) {
			continue
		}
		if deadline := job.Scheduling.Deadline; deadline != nil && now.After(*deadline) {
			job.Claim.LastReasonCode = domain.ReasonMaxWaitExceeded
			if err := s.expireJob(job, now); err != nil {
				return err
			}
			continue
		}
		if job.QueueEnteredAt.Add(time.Duration(job.Resource.MaxWaitMinutes) * time.Minute).Before(now) {
			job.Claim.LastReasonCode = domain.ReasonMaxWaitExceeded
			if err := s.expireJob(job, now); err != nil {
				return err
			}
			continue
		}
		project := projects[job.ProjectID]
		limit := 2
		if project != nil && project.ConcurrencyLimit > 0 {
			limit = project.ConcurrencyLimit
		}
		if active[job.ProjectID] >= limit {
			if job.Claim.LastReasonCode != "concurrency_limit" {
				job.Claim.LastReasonCode = "concurrency_limit"
				job.Claim.LastMessage = "concurrency limit reached"
				job.Claim.LastAction = "reason.concurrency_limit.action"
				if err := s.repo.SaveJob(job); err != nil {
					return err
				}
			}
			continue
		}

		if err := job.ApplyTransition(domain.TransitionInput{
			To: domain.StateClaiming, ReasonCode: domain.ReasonClaimStarted, Actor: s.actor, At: now,
		}); err != nil {
			return err
		}
		if err := s.repo.SaveJob(job); err != nil {
			return err
		}
		s.emit(domain.EventJobClaimStarted, job, s.actor, "event.job.claim.started", nil)
		claims++

		result := s.engine.Claim(ctx, job, project)
		switch {
		case result.OK():
			template, _ := s.catalog.Template(job.TemplateID)
			if spec, ok := s.catalog.GPU(result.Attempt.GPU); ok {
				planned := template.BaseMinutes * spec.SpeedFactor
				if max := float64(job.Execution.MaxRuntimeMinutes); max > 0 && planned > max {
					planned = max
				}
				result.Attempt.PlannedMinutes = planned
			}
			job.Attempts = append(job.Attempts, result.Attempt)
			job.Claim = domain.ClaimReport{CandidateGPUs: result.Candidates}
			if err := s.repo.SaveSession(result.Session); err != nil {
				return err
			}
			if err := job.ApplyTransition(domain.TransitionInput{
				To: domain.StateOffered, ReasonCode: domain.ReasonClaimSucceeded, Actor: s.actor, At: now,
				SessionID: result.Session.ID, AttemptID: result.Attempt.ID,
				CreditEffect: fmt.Sprintf("reserved %.3f", job.HoldCredits),
			}); err != nil {
				return err
			}
			if err := s.repo.SaveJob(job); err != nil {
				return err
			}
			active[job.ProjectID]++
			report.Claimed++
			s.emit(domain.EventJobClaimSucceeded, job, s.actor, "event.job.claim.succeeded",
				map[string]any{"gpu": result.Attempt.GPU})
			s.emit(domain.EventSessionAssigned, job, s.actor, "event.session.assigned", nil)

		case result.Class == provider.FailureBalance:
			job.Claim.LastReasonCode = domain.ReasonBalanceExhausted
			job.Claim.LastMessage = "external account balance exhausted"
			job.Claim.LastAction = "reason.provider_balance_exhausted.action"
			job.Claim.NextRetryAt = timePtr(now.Add(30 * time.Second))
			released := s.releaseHold(job, "ledger.release.balance")
			if err := job.ApplyTransition(domain.TransitionInput{
				To: domain.StateWaitingBudget, ReasonCode: domain.ReasonBalanceExhausted, Actor: s.actor, At: now,
				CreditEffect: fmt.Sprintf("released %.3f", released),
			}); err != nil {
				return err
			}
			if err := s.repo.SaveJob(job); err != nil {
				return err
			}
			s.emit(domain.EventJobClaimFailed, job, s.actor, "reason.provider_balance_exhausted.message", nil)

		default:
			job.Claim.Attempts++
			job.Claim.Rejections = appendCapped(job.Claim.Rejections, result.Rejections, 20)
			job.Claim.BackoffStep++
			job.Claim.NextRetryAt = timePtr(now.Add(s.engine.Backoff(job.Claim.BackoffStep)))
			job.Claim.LastReasonCode = reasonForClass(result.Class)
			job.Claim.LastMessage = result.Error.Error()
			job.Claim.LastAction = scheduler.Explain(job.Claim.LastReasonCode).ActionKey()
			candidates := result.Candidates
			if candidates == nil {
				candidates = job.Claim.CandidateGPUs
			}
			job.Claim.CandidateGPUs = candidates
			if err := job.ApplyTransition(domain.TransitionInput{
				To: domain.StateQueued, ReasonCode: job.Claim.LastReasonCode, Actor: s.actor, At: now,
			}); err != nil {
				return err
			}
			if err := s.repo.SaveJob(job); err != nil {
				return err
			}
			s.emit(domain.EventJobClaimFailed, job, s.actor,
				"event.job.claim.failed",
				map[string]any{"class": string(result.Class)})
		}
	}

	report.Queued += len(plans)
	return nil
}

func (s *Service) expireJob(job *domain.Job, now time.Time) error {
	released := s.releaseHold(job, "ledger.release.expired")
	if err := job.ApplyTransition(domain.TransitionInput{
		To: domain.StateExpired, ReasonCode: domain.ReasonMaxWaitExceeded, Actor: s.actor, At: now,
		CreditEffect: fmt.Sprintf("released %.3f", released),
	}); err != nil {
		return err
	}
	if err := s.repo.SaveJob(job); err != nil {
		return err
	}
	s.emit(domain.EventJobFailed, job, s.actor, "reason.max_wait_exceeded.message", nil)
	return nil
}

func (s *Service) chargeJob(job *domain.Job, attempt *domain.Attempt, amount float64) float64 {
	if amount <= 0 {
		return 0
	}
	if job.Budget.MaxCredits > 0 {
		remaining := job.Budget.MaxCredits - job.SpentCredits
		if amount > remaining {
			amount = remaining
		}
	}
	if amount > job.HoldCredits {
		amount = job.HoldCredits
	}
	if amount <= 0 {
		return 0
	}
	amount = round3(amount)
	if _, err := s.ledger.Capture(job.ProjectID, job.ID, amount, "ledger.capture.run", s.now()); err != nil {
		// Trust the ledger's outstanding reservation if it is smaller.
		available := s.ledger.ReservedForJob(job.ID)
		if available <= 0 {
			return 0
		}
		if available < amount {
			amount = available
		}
		if _, err := s.ledger.Capture(job.ProjectID, job.ID, amount, "ledger.capture.run", s.now()); err != nil {
			return 0
		}
	}
	job.SpentCredits = round3(job.SpentCredits + amount)
	job.HoldCredits = round3(job.HoldCredits - amount)
	if attempt != nil {
		attempt.Credits = round3(attempt.Credits + amount)
	}
	return amount
}

func (s *Service) releaseHold(job *domain.Job, reason string) float64 {
	if job.HoldCredits <= 0 {
		job.HoldCredits = 0
		return 0
	}
	amount := job.HoldCredits
	if reserved := s.ledger.ReservedForJob(job.ID); reserved < amount {
		amount = reserved
	}
	if amount <= 0 {
		job.HoldCredits = 0
		return 0
	}
	if _, err := s.ledger.Release(job.ProjectID, job.ID, amount, reason, s.now()); err != nil {
		return 0
	}
	job.HoldCredits = round3(job.HoldCredits - amount)
	return amount
}

func (s *Service) stopJobSession(ctx context.Context, job *domain.Job) {
	session, _ := s.findSession(job.ID)
	if session == nil {
		return
	}
	_ = s.provider.Stop(ctx, sessionRef(session))
	_ = s.repo.DeleteSession(session.ID)
}

func (s *Service) findSession(jobID string) (*domain.Session, bool) {
	for _, session := range s.repo.Sessions() {
		if session.JobID == jobID {
			return session, true
		}
	}
	return nil, false
}

func sessionRef(session *domain.Session) provider.SessionRef {
	return provider.SessionRef{
		JobID: session.JobID, AttemptID: session.AttemptID, AccountID: session.AccountID,
		SessionID: session.ID, FencingToken: session.FencingToken,
	}
}

func (s *Service) usageByUser(jobs []*domain.Job, now time.Time) map[string]float64 {
	users := make(map[string]bool)
	for _, job := range jobs {
		users[job.SubmittedBy] = true
	}
	out := make(map[string]float64, len(users))
	for user := range users {
		points := s.repo.Usage(user)
		history := make(map[time.Time]float64, len(points))
		for _, point := range points {
			history[point.At] += point.Credits
		}
		out[user] = priority.FairShareUsage(now, history)
	}
	return out
}

func reasonForClass(class provider.FailureClass) string {
	switch class {
	case provider.FailureInventory:
		return domain.ReasonInventoryEmpty
	case provider.FailureConflict:
		return domain.ReasonAccountConflict
	case provider.FailureIneligible:
		return domain.ReasonIneligible
	case provider.FailureQuota:
		return domain.ReasonQuotaExhausted
	case provider.FailureBalance:
		return domain.ReasonBalanceExhausted
	case provider.FailureTimeout:
		return domain.ReasonProviderTimeout
	case provider.FailureReclaimed:
		return domain.ReasonReclaimed
	case provider.FailureFenced:
		return "fencing_mismatch"
	default:
		return domain.ReasonInventoryEmpty
	}
}

func appendCapped(current []domain.Rejection, extra []domain.Rejection, cap int) []domain.Rejection {
	out := append(current, extra...)
	if len(out) > cap {
		out = out[len(out)-cap:]
	}
	return out
}

func timePtr(t time.Time) *time.Time { return &t }

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
