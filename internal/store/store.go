// Package store provides repositories for the control plane. The V1
// implementation is in-memory; the Repository interface is the seam for a
// PostgreSQL adapter later.
package store

import (
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/cosharelab/cosharelab/internal/domain"
)

// Sentinel errors.
var (
	ErrNotFound = errors.New("store: not found")
	ErrConflict = errors.New("store: already exists")
)

// Stats is a cheap health/aggregate snapshot.
type Stats struct {
	Total       int            `json:"total"`
	Active      int            `json:"active"`
	ByState     map[string]int `json:"byState"`
	Projects    int            `json:"projects"`
	Events      int            `json:"events"`
	UsagePoints int            `json:"usagePoints"`
}

// Repository is the persistence port. Jobs are cloned at every boundary so
// readers can never observe a partially updated aggregate.
type Repository interface {
	CreateProject(project *domain.Project) error
	Project(id string) (*domain.Project, bool)
	Projects() []*domain.Project
	UpdateProject(id string, mutate func(*domain.Project) error) error
	DeleteProject(id string) error
	DeleteJobsByProject(projectID string) error

	SaveJob(job *domain.Job) error
	Job(id string) (*domain.Job, bool)
	Jobs() []*domain.Job
	UpdateJob(id string, mutate func(*domain.Job) error) error
	ActiveJobCount(projectID string) int

	AppendEvent(event domain.Event)
	Events(limit int) []domain.Event

	AddUsage(point domain.UsagePoint)
	Usage(userID string) []domain.UsagePoint

	SaveSession(session *domain.Session) error
	Session(id string) (*domain.Session, bool)
	Sessions() []*domain.Session
	DeleteSession(id string) error

	Stats() Stats
}

// New is the repository factory.
func New(kind string) (Repository, error) {
	switch kind {
	case "memory", "in-memory", "":
		return NewMemory(), nil
	default:
		return nil, fmt.Errorf("store: unsupported repository %q", kind)
	}
}

const eventRetention = 1000

// Memory is a mutex-protected repository. One lock is enough: the write volume
// of the slice is tiny and ordered reads matter more than parallelism.
type Memory struct {
	mu       sync.RWMutex
	projects map[string]*domain.Project
	jobs     map[string]*domain.Job
	sessions map[string]*domain.Session
	events   []domain.Event
	usage    map[string][]domain.UsagePoint
}

// NewMemory creates an empty in-memory repository.
func NewMemory() *Memory {
	return &Memory{
		projects: make(map[string]*domain.Project),
		jobs:     make(map[string]*domain.Job),
		sessions: make(map[string]*domain.Session),
		usage:    make(map[string][]domain.UsagePoint),
	}
}

// CreateProject implements Repository.
func (m *Memory) CreateProject(project *domain.Project) error {
	if project == nil || project.ID == "" {
		return fmt.Errorf("store: project id is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.projects[project.ID]; exists {
		return ErrConflict
	}
	m.projects[project.ID] = project.Clone()
	return nil
}

// Project implements Repository.
func (m *Memory) Project(id string) (*domain.Project, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	project, ok := m.projects[id]
	if !ok {
		return nil, false
	}
	return project.Clone(), true
}

// Projects implements Repository, oldest first.
func (m *Memory) Projects() []*domain.Project {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*domain.Project, 0, len(m.projects))
	for _, project := range m.projects {
		out = append(out, project.Clone())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// UpdateProject applies mutate to a private copy and only commits on success.
func (m *Memory) UpdateProject(id string, mutate func(*domain.Project) error) error {
	if mutate == nil {
		return fmt.Errorf("store: mutate func is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	project, ok := m.projects[id]
	if !ok {
		return ErrNotFound
	}
	working := project.Clone()
	if err := mutate(working); err != nil {
		return err
	}
	m.projects[id] = working
	return nil
}

// DeleteProject removes a project. Ledger entries remain for audit.
func (m *Memory) DeleteProject(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.projects, id)
	return nil
}

// DeleteJobsByProject removes the jobs that belong to a deleted project.
func (m *Memory) DeleteJobsByProject(projectID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, job := range m.jobs {
		if job.ProjectID == projectID {
			delete(m.jobs, id)
		}
	}
	return nil
}

// SaveJob implements Repository as an upsert.
func (m *Memory) SaveJob(job *domain.Job) error {
	if job == nil || job.ID == "" {
		return fmt.Errorf("store: job id is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.jobs[job.ID] = job.Clone()
	return nil
}

// Job implements Repository.
func (m *Memory) Job(id string) (*domain.Job, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	job, ok := m.jobs[id]
	if !ok {
		return nil, false
	}
	return job.Clone(), true
}

// Jobs implements Repository, newest first.
func (m *Memory) Jobs() []*domain.Job {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*domain.Job, 0, len(m.jobs))
	for _, job := range m.jobs {
		out = append(out, job.Clone())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

// UpdateJob applies mutate to a private copy and only commits on success.
func (m *Memory) UpdateJob(id string, mutate func(*domain.Job) error) error {
	if mutate == nil {
		return fmt.Errorf("store: mutate func is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[id]
	if !ok {
		return ErrNotFound
	}
	working := job.Clone()
	if err := mutate(working); err != nil {
		return err
	}
	m.jobs[id] = working
	return nil
}

// ActiveJobCount counts jobs that hold or will hold project resources.
func (m *Memory) ActiveJobCount(projectID string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	count := 0
	for _, job := range m.jobs {
		if job.ProjectID != projectID {
			continue
		}
		if job.State.OccupiesResources() || job.State == domain.StateQueued ||
			job.State == domain.StateWaitingBudget {
			count++
		}
	}
	return count
}

// AppendEvent implements Repository and bounds retention.
func (m *Memory) AppendEvent(event domain.Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, event)
	if len(m.events) > eventRetention {
		m.events = append([]domain.Event(nil), m.events[len(m.events)-eventRetention:]...)
	}
}

// Events returns newest first.
func (m *Memory) Events(limit int) []domain.Event {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]domain.Event, 0, len(m.events))
	for i := len(m.events) - 1; i >= 0; i-- {
		out = append(out, m.events[i])
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// AddUsage implements Repository.
func (m *Memory) AddUsage(point domain.UsagePoint) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.usage[point.UserID] = append(m.usage[point.UserID], point)
}

// Usage implements Repository, oldest first.
func (m *Memory) Usage(userID string) []domain.UsagePoint {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]domain.UsagePoint(nil), m.usage[userID]...)
}

// SaveSession implements Repository.
func (m *Memory) SaveSession(session *domain.Session) error {
	if session == nil || session.ID == "" {
		return fmt.Errorf("store: session id is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[session.ID] = session.Clone()
	return nil
}

// Session implements Repository.
func (m *Memory) Session(id string) (*domain.Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	session, ok := m.sessions[id]
	if !ok {
		return nil, false
	}
	return session.Clone(), true
}

// Sessions returns every session, oldest first.
func (m *Memory) Sessions() []*domain.Session {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*domain.Session, 0, len(m.sessions))
	for _, session := range m.sessions {
		out = append(out, session.Clone())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// DeleteSession implements Repository.
func (m *Memory) DeleteSession(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, id)
	return nil
}

// Stats implements Repository.
func (m *Memory) Stats() Stats {
	m.mu.RLock()
	defer m.mu.RUnlock()
	stats := Stats{
		Total:       len(m.jobs),
		ByState:     make(map[string]int),
		Projects:    len(m.projects),
		Events:      len(m.events),
		UsagePoints: 0,
	}
	for _, job := range m.jobs {
		stats.ByState[string(job.State)]++
		if job.State.OccupiesResources() {
			stats.Active++
		}
	}
	for _, points := range m.usage {
		stats.UsagePoints += len(points)
	}
	return stats
}

// SeedUsage inserts historical usage points. It exists for demo data and tests.
func (m *Memory) SeedUsage(points ...domain.UsagePoint) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, point := range points {
		m.usage[point.UserID] = append(m.usage[point.UserID], point)
	}
}

var _ Repository = (*Memory)(nil)
