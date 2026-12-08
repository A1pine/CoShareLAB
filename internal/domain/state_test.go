package domain_test

import (
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
)

func TestApplyTransitionRecordsAuditTrail(t *testing.T) {
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	job := &domain.Job{ID: "job_1", State: domain.StateDraft}

	steps := []struct {
		to     domain.State
		reason string
	}{
		{domain.StateValidating, domain.ReasonSubmitted},
		{domain.StateQueued, domain.ReasonBudgetHeld},
		{domain.StateClaiming, domain.ReasonClaimStarted},
		{domain.StateOffered, domain.ReasonClaimSucceeded},
		{domain.StateStarting, domain.ReasonClaimSucceeded},
		{domain.StateSmokeTest, domain.ReasonStarted},
		{domain.StateRunning, domain.ReasonSmokePassed},
		{domain.StateFinalizing, domain.ReasonFinalized},
		{domain.StateSucceeded, domain.ReasonFinalized},
	}

	for i, step := range steps {
		err := job.ApplyTransition(domain.TransitionInput{
			To:         step.to,
			ReasonCode: step.reason,
			Actor:      "scheduler",
			At:         now.Add(time.Duration(i) * time.Minute),
		})
		if err != nil {
			t.Fatalf("step %d (%s): %v", i, step.to, err)
		}
	}

	if job.State != domain.StateSucceeded {
		t.Fatalf("state = %s, want SUCCEEDED", job.State)
	}
	if len(job.Transitions) != len(steps) {
		t.Fatalf("transitions = %d, want %d", len(job.Transitions), len(steps))
	}
	first := job.Transitions[0]
	if first.From != domain.StateDraft || first.To != domain.StateValidating {
		t.Fatalf("first transition = %s -> %s", first.From, first.To)
	}
	if first.MessageKey != "reason.submitted.message" {
		t.Fatalf("message key = %q", first.MessageKey)
	}
	if job.CompletedAt == nil {
		t.Fatal("completed at must be set for a terminal state")
	}
}

func TestApplyTransitionRejectsIllegalEdge(t *testing.T) {
	now := time.Now()
	job := &domain.Job{ID: "job_1", State: domain.StateQueued}

	err := job.ApplyTransition(domain.TransitionInput{
		To:         domain.StateSucceeded,
		ReasonCode: "skip",
		Actor:      "tester",
		At:         now,
	})
	if err == nil {
		t.Fatal("expected illegal transition to be rejected")
	}
	if job.State != domain.StateQueued {
		t.Fatalf("state mutated to %s after rejection", job.State)
	}
	if len(job.Transitions) != 0 {
		t.Fatal("rejected transition must not be recorded")
	}
}

func TestQueueEntryTimestampResetsOnRequeue(t *testing.T) {
	first := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	second := first.Add(20 * time.Minute)
	job := &domain.Job{ID: "job_1", State: domain.StateDraft}

	mustTransition(t, job, domain.StateValidating, first)
	mustTransition(t, job, domain.StateQueued, first.Add(time.Minute))
	if !job.QueueEnteredAt.Equal(first.Add(time.Minute)) {
		t.Fatalf("queue entered = %v", job.QueueEnteredAt)
	}

	job.State = domain.StateQueued
	mustTransition(t, job, domain.StateClaiming, first.Add(2*time.Minute))
	mustTransition(t, job, domain.StateQueued, second)
	if !job.QueueEnteredAt.Equal(second) {
		t.Fatalf("requeue must reset age anchor, got %v", job.QueueEnteredAt)
	}
}

func TestCloneIsDeepForMutableSlices(t *testing.T) {
	deadline := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	job := &domain.Job{
		ID:         "job_1",
		Resource:   domain.ResourcePolicy{GPUPreference: []domain.GPUModel{domain.GPUL4}},
		Scheduling: domain.SchedulePolicy{Deadline: &deadline},
		Attempts:   []*domain.Attempt{{ID: "att_1", GPU: domain.GPUL4}},
		Labels:     map[string]string{"kind": "video"},
	}

	clone := job.Clone()
	clone.Resource.GPUPreference[0] = domain.GPUT4
	clone.Attempts[0].GPU = domain.GPUT4
	clone.Labels["kind"] = "audio"
	*clone.Scheduling.Deadline = clone.Scheduling.Deadline.Add(time.Hour)

	if job.Resource.GPUPreference[0] != domain.GPUL4 {
		t.Fatal("gpu preference slice was shared")
	}
	if job.Attempts[0].GPU != domain.GPUL4 {
		t.Fatal("attempt pointer was shared")
	}
	if job.Labels["kind"] != "video" {
		t.Fatal("labels map was shared")
	}
	if !job.Scheduling.Deadline.Equal(deadline) {
		t.Fatal("deadline pointer was shared")
	}
}

func TestPreemptionAndCheckpointCapability(t *testing.T) {
	job := &domain.Job{}
	if job.Preemptible() {
		t.Fatal("default job must not be preemptible")
	}
	job.Resource.AllowPreemption = true
	if !job.Preemptible() {
		t.Fatal("explicit opt-in must be preemptible")
	}
	if job.Checkpointable() {
		t.Fatal("zero checkpoint interval must not be checkpointable")
	}
	job.Execution.CheckpointIntervalMins = 10
	if !job.Checkpointable() {
		t.Fatal("checkpoint interval must enable checkpointing")
	}
}

func mustTransition(t *testing.T, job *domain.Job, to domain.State, at time.Time) {
	t.Helper()
	if err := job.ApplyTransition(domain.TransitionInput{
		To:         to,
		ReasonCode: "test",
		Actor:      "tester",
		At:         at,
	}); err != nil {
		t.Fatalf("transition to %s: %v", to, err)
	}
}
