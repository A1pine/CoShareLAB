package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/store"
)

var t0 = time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)

func TestFactory(t *testing.T) {
	repo, err := store.New("memory")
	if err != nil || repo == nil {
		t.Fatalf("factory: %v", err)
	}
	if _, err := store.New("postgres"); err == nil {
		t.Fatal("unknown repository must fail")
	}
}

func TestProjectCreateConflictAndClone(t *testing.T) {
	repo := store.NewMemory()
	project := &domain.Project{ID: "proj_1", Name: "Studio", AllowedGPUs: []domain.GPUModel{domain.GPUL4}, CreatedAt: t0}
	if err := repo.CreateProject(project); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateProject(project); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate err = %v", err)
	}

	project.AllowedGPUs[0] = domain.GPUT4
	got, ok := repo.Project("proj_1")
	if !ok || got.AllowedGPUs[0] != domain.GPUL4 {
		t.Fatal("project was not cloned on write")
	}
	got.Name = "mutated"
	again, _ := repo.Project("proj_1")
	if again.Name != "Studio" {
		t.Fatal("project was not cloned on read")
	}
}

func TestJobSaveAndUpdateIsolation(t *testing.T) {
	repo := store.NewMemory()
	job := &domain.Job{ID: "job_1", ProjectID: "proj_1", State: domain.StateQueued, CreatedAt: t0}
	if err := repo.SaveJob(job); err != nil {
		t.Fatal(err)
	}
	job.State = domain.StateRunning
	stored, ok := repo.Job("job_1")
	if !ok || stored.State != domain.StateQueued {
		t.Fatal("job was not cloned on write")
	}

	if err := repo.UpdateJob("job_1", func(j *domain.Job) error {
		j.State = domain.StateClaiming
		return nil
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	stored, _ = repo.Job("job_1")
	if stored.State != domain.StateClaiming {
		t.Fatalf("state = %s", stored.State)
	}
}

func TestUpdateJobRollsBackOnError(t *testing.T) {
	repo := store.NewMemory()
	_ = repo.SaveJob(&domain.Job{ID: "job_1", State: domain.StateQueued})
	sentinel := errors.New("boom")
	err := repo.UpdateJob("job_1", func(j *domain.Job) error {
		j.State = domain.StateRunning
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v", err)
	}
	stored, _ := repo.Job("job_1")
	if stored.State != domain.StateQueued {
		t.Fatalf("failed update must not commit, state = %s", stored.State)
	}
	if err := repo.UpdateJob("missing", func(*domain.Job) error { return nil }); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing update err = %v", err)
	}
}

func TestActiveJobCount(t *testing.T) {
	repo := store.NewMemory()
	for _, tc := range []struct {
		id    string
		state domain.State
	}{
		{"a", domain.StateQueued},
		{"b", domain.StateRunning},
		{"c", domain.StateSucceeded},
		{"d", domain.StateCancelled},
	} {
		_ = repo.SaveJob(&domain.Job{ID: tc.id, ProjectID: "proj_1", State: tc.state})
	}
	_ = repo.SaveJob(&domain.Job{ID: "other", ProjectID: "proj_2", State: domain.StateRunning})
	if got := repo.ActiveJobCount("proj_1"); got != 2 {
		t.Fatalf("active = %d, want 2", got)
	}
}

func TestEventsAreNewestFirstAndBounded(t *testing.T) {
	repo := store.NewMemory()
	for i := 0; i < 1005; i++ {
		repo.AppendEvent(domain.Event{ID: "e", At: t0.Add(time.Duration(i) * time.Second)})
	}
	if got := repo.Events(0); len(got) != 1000 {
		t.Fatalf("retained events = %d, want 1000", len(got))
	}
	if got := repo.Events(3); len(got) != 3 || !got[0].At.After(got[1].At) {
		t.Fatalf("limited events = %+v", got)
	}
}

func TestUsageAndStats(t *testing.T) {
	repo := store.NewMemory()
	repo.AddUsage(domain.UsagePoint{UserID: "u1", Credits: 2, At: t0})
	repo.SeedUsage(domain.UsagePoint{UserID: "u1", Credits: 3, At: t0.Add(time.Hour)})
	if got := repo.Usage("u1"); len(got) != 2 {
		t.Fatalf("usage = %d", len(got))
	}
	_ = repo.SaveJob(&domain.Job{ID: "job_1", ProjectID: "proj_1", State: domain.StateRunning})
	stats := repo.Stats()
	if stats.Total != 1 || stats.Active != 1 || stats.ByState[string(domain.StateRunning)] != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	if stats.UsagePoints != 2 {
		t.Fatalf("usage points = %d", stats.UsagePoints)
	}
}
