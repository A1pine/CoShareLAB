package priority_test

import (
	"math"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/priority"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func TestWeightsSumToOne(t *testing.T) {
	w := priority.DefaultWeights
	sum := w.Age + w.FairShare + w.QOS + w.DeadlineUrgency + w.CapabilityFit + w.BackfillFit
	if math.Abs(sum-1) > 1e-9 {
		t.Fatalf("weights sum = %v", sum)
	}
}

func TestAgeGrowsAndSaturates(t *testing.T) {
	base := priority.Input{
		Now: now, QueueEnteredAt: now, QOSScore: 68,
		MedianUsageCredits: 10, RecentUsageCredits: 5,
		EstimatedMinutes: 20, MaxRuntimeMinutes: 60, CapabilityFit: 0.8,
	}

	just := priority.Compute(base)
	at30 := priority.Compute(withWait(base, 30*time.Minute))
	at120 := priority.Compute(withWait(base, 120*time.Minute))

	if just.Age != 0 {
		t.Fatalf("fresh queue age = %v", just.Age)
	}
	if !(at30.Age > just.Age && at120.Age > at30.Age) {
		t.Fatalf("age must grow: %v %v %v", just.Age, at30.Age, at120.Age)
	}
	if at120.Age > 100 {
		t.Fatalf("age must saturate at 100, got %v", at120.Age)
	}
}

func TestFairShareFavorsLowUsage(t *testing.T) {
	base := priority.Input{
		Now: now, QueueEnteredAt: now.Add(-10 * time.Minute), QOSScore: 68,
		EstimatedMinutes: 20, MaxRuntimeMinutes: 60,
	}

	light := base
	light.RecentUsageCredits, light.MedianUsageCredits = 0, 20
	heavy := base
	heavy.RecentUsageCredits, heavy.MedianUsageCredits = 20, 20

	lightScore := priority.Compute(light)
	heavyScore := priority.Compute(heavy)
	if lightScore.FairShare <= heavyScore.FairShare {
		t.Fatalf("light %v must outrank heavy %v", lightScore.FairShare, heavyScore.FairShare)
	}
	if lightScore.Total <= heavyScore.Total {
		t.Fatalf("total: light %v must outrank heavy %v", lightScore.Total, heavyScore.Total)
	}
	if heavyScore.Total < 0 || heavyScore.Total > 100 {
		t.Fatalf("total out of range: %v", heavyScore.Total)
	}
}

func TestDeadlineUrgency(t *testing.T) {
	base := priority.Input{
		Now: now, QueueEnteredAt: now.Add(-10 * time.Minute), QOSScore: 68,
		EstimatedMinutes: 20, MaxRuntimeMinutes: 60,
	}
	none := priority.Compute(base)
	if none.DeadlineUrgency != 35 {
		t.Fatalf("no deadline urgency = %v, want 35", none.DeadlineUrgency)
	}

	tight := now.Add(10 * time.Minute)
	base.Deadline = &tight
	urgent := priority.Compute(base)
	if urgent.DeadlineUrgency <= none.DeadlineUrgency {
		t.Fatalf("tight deadline %v must exceed neutral %v", urgent.DeadlineUrgency, none.DeadlineUrgency)
	}

	far := now.Add(48 * time.Hour)
	base.Deadline = &far
	relaxed := priority.Compute(base)
	if relaxed.DeadlineUrgency != 0 {
		t.Fatalf("far deadline urgency = %v, want 0", relaxed.DeadlineUrgency)
	}

	past := now.Add(-time.Minute)
	base.Deadline = &past
	if got := priority.Compute(base).DeadlineUrgency; got != 100 {
		t.Fatalf("overdue urgency = %v, want 100", got)
	}
}

func TestCapabilityFit(t *testing.T) {
	exact := priority.CapabilityFit(24, 24, 0.92)
	over := priority.CapabilityFit(80, 24, 0.92)
	small := priority.CapabilityFit(16, 24, 0.98)
	if small != 0 {
		t.Fatalf("insufficient VRAM fit = %v, want 0", small)
	}
	if !(exact > over) {
		t.Fatalf("exact fit %v must beat oversized %v", exact, over)
	}
	if exact <= 0 || exact > 1 {
		t.Fatalf("fit out of range: %v", exact)
	}
}

func TestBackfillFit(t *testing.T) {
	if priority.BackfillFit(10, 0) != 0 {
		t.Fatal("no gap must not fit")
	}
	if priority.BackfillFit(20, 10) != 0 {
		t.Fatal("job longer than gap must not fit")
	}
	if got := priority.BackfillFit(5, 10); got != 0.5 {
		t.Fatalf("half gap fit = %v, want 0.5", got)
	}
}

func TestComputeStaysBounded(t *testing.T) {
	deadline := now.Add(-time.Hour)
	extreme := priority.Input{
		Now: now, QueueEnteredAt: now.Add(-1000 * time.Hour),
		Deadline: &deadline, QOSScore: 1000,
		RecentUsageCredits: 0, MedianUsageCredits: 1,
		EstimatedMinutes: 10000, MaxRuntimeMinutes: 60,
		CapabilityFit: 5, BackfillFit: 5,
	}
	score := priority.Compute(extreme)
	if score.Total < 0 || score.Total > 100 {
		t.Fatalf("total = %v", score.Total)
	}
	if score.SizePenalty > 15 {
		t.Fatalf("size penalty = %v, want capped at 15", score.SizePenalty)
	}
	if score.CapabilityFit != 100 || score.BackfillFit != 100 {
		t.Fatalf("fit values must clamp: %+v", score)
	}
}

func TestFairShareUsageDecaysByHalfInSevenDays(t *testing.T) {
	usage := map[time.Time]float64{
		now:                           10,
		now.Add(-7 * 24 * time.Hour):  10,
		now.Add(-30 * 24 * time.Hour): 40,
	}
	got := priority.FairShareUsage(now, usage)
	want := 10 + 5 + 40*math.Pow(0.5, 30.0/7.0)
	if math.Abs(got-want) > 1e-6 {
		t.Fatalf("usage = %v, want %v", got, want)
	}
}

func withWait(in priority.Input, wait time.Duration) priority.Input {
	in.QueueEnteredAt = in.Now.Add(-wait)
	return in
}
