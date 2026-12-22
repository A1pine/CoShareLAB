// Package app contains the use cases of the control plane: submission,
// policy actions and the tick loop that advances claims, runs and settlement.
// It is the only package allowed to coordinate the ledger, the scheduler and
// the repository, which keeps those components independently testable.
package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/events"
	"github.com/cosharelab/cosharelab/internal/i18n"
	"github.com/cosharelab/cosharelab/internal/ledger"
	"github.com/cosharelab/cosharelab/internal/provider"
	"github.com/cosharelab/cosharelab/internal/scheduler"
	"github.com/cosharelab/cosharelab/internal/store"
)

// Sentinel errors returned by the service.
var (
	ErrNotFound          = errors.New("app: not found")
	ErrForbidden         = errors.New("app: forbidden")
	ErrProjectBusy       = errors.New("app: project has active jobs")
	ErrProjectNotPrivate = errors.New("app: collaborators require a private project")
)

// ValidationError carries a field-level reason and a concrete next action.
type ValidationError struct {
	Code   string            `json:"code"`
	Field  string            `json:"field,omitempty"`
	Params map[string]string `json:"params,omitempty"`
}

func (e *ValidationError) Error() string {
	if e.Field != "" {
		return e.Code + " (" + e.Field + ")"
	}
	return e.Code
}

// Config wires the application service.
type Config struct {
	Repo     store.Repository
	Ledger   *ledger.Service
	Catalog  *domain.Catalog
	Engine   *scheduler.Engine
	Provider provider.Adapter
	Broker   *events.Broker
	Clock    func() time.Time
	// Step is the simulated time advanced by one Tick.
	Step         time.Duration
	DefaultActor string
}

// Service is the control-plane application.
type Service struct {
	mu       sync.RWMutex
	repo     store.Repository
	ledger   *ledger.Service
	catalog  *domain.Catalog
	engine   *scheduler.Engine
	provider provider.Adapter
	broker   *events.Broker
	clock    func() time.Time
	step     time.Duration
	actor    string
	bundle   *i18n.Bundle
	ticks    uint64
	started  time.Time
}

// New builds a service with safe defaults.
func New(cfg Config) *Service {
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	if cfg.Step <= 0 {
		cfg.Step = 30 * time.Second
	}
	if cfg.Catalog == nil {
		cfg.Catalog = domain.DefaultCatalog()
	}
	if cfg.DefaultActor == "" {
		cfg.DefaultActor = "scheduler"
	}
	if cfg.Broker == nil {
		cfg.Broker = events.New(128)
	}
	return &Service{
		repo: cfg.Repo, ledger: cfg.Ledger, catalog: cfg.Catalog, engine: cfg.Engine,
		provider: cfg.Provider, broker: cfg.Broker, clock: cfg.Clock, step: cfg.Step,
		actor: cfg.DefaultActor, bundle: i18n.Default(), started: cfg.Clock(),
	}
}

// Ticks returns the number of completed scheduler ticks.
func (s *Service) Ticks() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ticks
}

// Step exposes the simulated tick duration.
func (s *Service) Step() time.Duration { return s.step }

func (s *Service) now() time.Time { return s.clock() }

// locale resolves the request language, defaulting to Chinese.
func (s *Service) locale(overrides []i18n.Locale) i18n.Locale {
	if len(overrides) > 0 && overrides[0].Valid() {
		return overrides[0]
	}
	return i18n.ZH
}

// QuoteRequest is a side-effect-free pricing request.
type QuoteRequest struct {
	ProjectID  string                `json:"projectId"`
	TemplateID string                `json:"templateId"`
	Resource   domain.ResourcePolicy `json:"resource"`
	Execution  domain.Execution      `json:"execution"`
	Budget     domain.BudgetPolicy   `json:"budget"`
	Scheduling domain.SchedulePolicy `json:"scheduling"`
	// Actor and PlatformAdmin are filled by the transport from the authenticated
	// session. They are never decoded from the request body, so a caller cannot
	// claim project-owner privileges for privileged QOS tiers.
	Actor         string `json:"-"`
	PlatformAdmin bool   `json:"-"`
}

// SubmitRequest is a quote plus identity and display metadata.
type SubmitRequest struct {
	QuoteRequest
	DisplayName string            `json:"displayName"`
	SubmittedBy string            `json:"submittedBy"`
	Inputs      []domain.InputRef `json:"inputArtifacts"`
}

// Quote is the frozen comparison table shown before submission.
type Quote struct {
	Template          domain.Template       `json:"template"`
	Estimates         []domain.CostEstimate `json:"estimates"`
	Recommended       *domain.CostEstimate  `json:"recommended,omitempty"`
	RequestedHold     float64               `json:"requestedHold"`
	MaxRuntimeMinutes int                   `json:"maxRuntimeMinutes"`
	EffectiveMinVRAM  int                   `json:"effectiveMinVramGb"`
	Warnings          []string              `json:"warnings,omitempty"`
}

type prepared struct {
	project    *domain.Project
	template   domain.Template
	resource   domain.ResourcePolicy
	execution  domain.Execution
	budget     domain.BudgetPolicy
	scheduling domain.SchedulePolicy
	estimates  []domain.CostEstimate
	primary    domain.CostEstimate
	hold       float64
}

// Quote validates a request and returns candidate estimates without mutating
// anything. The same preparation is reused by Submit, so the shown price and
// the charged reservation cannot drift.
func (s *Service) Quote(req QuoteRequest, locales ...i18n.Locale) (*Quote, error) {
	locale := s.locale(locales)
	prep, err := s.prepare(req)
	if err != nil {
		return nil, err
	}
	quote := &Quote{
		Template:          s.localizedTemplate(prep.template, locale),
		Estimates:         prep.estimates,
		RequestedHold:     prep.hold,
		MaxRuntimeMinutes: prep.execution.MaxRuntimeMinutes,
		EffectiveMinVRAM:  prep.resource.MinVRAMGB,
	}
	domain.MarkRecommendation(quote.Estimates)
	for i := range quote.Estimates {
		if quote.Estimates[i].Recommended {
			quoted := quote.Estimates[i]
			quote.Recommended = &quoted
		}
	}
	if len(quote.Estimates) > 0 {
		cheapest := quote.Estimates[0].LowCredits
		for _, estimate := range quote.Estimates {
			if estimate.FitsVRAM && estimate.LowCredits < cheapest {
				cheapest = estimate.LowCredits
			}
		}
		if prep.budget.MaxCredits > 0 && prep.budget.MaxCredits < cheapest {
			quote.Warnings = append(quote.Warnings, s.bundle.T(locale, "warning.budget_low", map[string]string{
				"budget":   fmt.Sprintf("%.2f", prep.budget.MaxCredits),
				"cheapest": fmt.Sprintf("%.2f", cheapest),
			}))
		}
	}
	if prep.execution.MaxRuntimeMinutes < int(math.Ceil(prep.primary.RuntimeMinutes)) {
		quote.Warnings = append(quote.Warnings, s.bundle.T(locale, "warning.runtime_short", nil))
	}
	return quote, nil
}

func (s *Service) prepare(req QuoteRequest) (prepared, error) {
	var prep prepared
	if req.ProjectID == "" {
		return prep, &ValidationError{Code: "project_required", Field: "projectId"}
	}
	project, ok := s.repo.Project(req.ProjectID)
	if !ok {
		return prep, ErrNotFound
	}
	template, ok := s.catalog.Template(req.TemplateID)
	if !ok {
		return prep, &ValidationError{Code: "template_unknown", Field: "templateId"}
	}

	scheduling := req.Scheduling
	if scheduling.QOS == "" {
		scheduling.QOS = project.DefaultQOS
	}
	if scheduling.QOS == "" {
		scheduling.QOS = domain.QOSStandard
	}
	if !s.catalog.ValidQOS(scheduling.QOS) {
		return prep, &ValidationError{Code: "qos_unknown", Field: "scheduling.qos"}
	}
	if scheduling.QOS == domain.QOSUrgent &&
		!req.PlatformAdmin && (req.Actor == "" || project.OwnerID != req.Actor) {
		return prep, &ValidationError{Code: "qos_approval_required", Field: "scheduling.qos"}
	}
	profile := s.catalog.QOSProfile(scheduling.QOS)

	resource := req.Resource
	gpus, err := s.catalog.NormalizeGPUs(resource.GPUPreference)
	if err != nil {
		if len(resource.GPUPreference) == 0 {
			gpus = append([]domain.GPUModel(nil), template.DefaultGPUs...)
		} else {
			return prep, &ValidationError{Code: "gpu_invalid", Field: "resource.gpuPreference"}
		}
	}
	if resource.MinVRAMGB <= 0 {
		resource.MinVRAMGB = template.MinVRAMGB
	}
	if resource.MaxWaitMinutes <= 0 {
		resource.MaxWaitMinutes = 60
	}
	resource.GPUPreference = gpus

	execution := req.Execution
	if strings.TrimSpace(execution.Command) == "" {
		execution.Command = template.DefaultCommand
	}
	if execution.MaxRuntimeMinutes <= 0 {
		execution.MaxRuntimeMinutes = 90
	}
	if execution.MaxRuntimeMinutes > profile.MaxRuntimeMinutes {
		return prep, &ValidationError{Code: "runtime_limit", Field: "execution.maxRuntimeMinutes",
			Params: map[string]string{"tier": string(profile.Key), "minutes": fmt.Sprint(profile.MaxRuntimeMinutes)}}
	}
	if execution.SmokeTestSeconds <= 0 {
		execution.SmokeTestSeconds = template.SmokeSeconds
	}
	if execution.SmokeTestSeconds <= 0 {
		execution.SmokeTestSeconds = 2
	}
	if execution.SmokeTestCommand == "" {
		execution.SmokeTestCommand = template.SmokeCommand
	}
	if execution.CheckpointIntervalMins < 0 {
		return prep, &ValidationError{Code: "checkpoint_invalid", Field: "execution.checkpointIntervalMinutes"}
	}
	if execution.CheckpointIntervalMins == 0 {
		execution.CheckpointIntervalMins = template.CheckpointMins
	}
	if execution.OutputDirectory == "" {
		execution.OutputDirectory = "/output"
	}

	budget := req.Budget
	if budget.MaxCredits <= 0 {
		return prep, &ValidationError{Code: "budget_required", Field: "budget.maxCredits"}
	}
	// MaxCredits is a hard budget cap. The legacy autoStopAtLimit flag must not
	// be able to disable the fuse: the hold is capped at MaxCredits, so a job
	// that kept running past the cap would consume GPU time for free.
	budget.AutoStopAtLimit = true
	if budget.WarningThreshold == 0 {
		budget.WarningThreshold = 0.8
	}
	if budget.WarningThreshold <= 0 || budget.WarningThreshold >= 1 {
		return prep, &ValidationError{Code: "warning_invalid", Field: "budget.warningThreshold"}
	}
	if scheduling.Deadline != nil && scheduling.Deadline.Before(s.now()) {
		return prep, &ValidationError{Code: "deadline_past", Field: "scheduling.deadline"}
	}
	if project.DailyCreditLimit > 0 && s.spentToday(project.ID, s.now()) >= project.DailyCreditLimit {
		return prep, &ValidationError{Code: "daily_limit_reached", Field: "budget.maxCredits"}
	}

	candidates := append([]domain.GPUModel(nil), gpus...)
	if resource.AllowFallback {
		for _, fallback := range []domain.GPUModel{domain.GPUT4, domain.GPUL4} {
			if !containsGPU(candidates, fallback) {
				candidates = append(candidates, fallback)
			}
		}
	}

	fallbackAllowed := false
	for _, model := range candidates {
		if !project.AllowsGPU(model) {
			continue
		}
		estimate, err := s.catalog.Estimate(template, model, scheduling.QOS,
			execution.MaxRuntimeMinutes, resource.MinVRAMGB)
		if err != nil {
			continue
		}
		prep.estimates = append(prep.estimates, estimate)
		fallbackAllowed = fallbackAllowed || estimate.FitsVRAM
	}
	if len(prep.estimates) == 0 {
		return prep, &ValidationError{Code: "no_candidate", Field: "resource.gpuPreference"}
	}
	if !fallbackAllowed {
		return prep, &ValidationError{Code: "vram_unsatisfied", Field: "resource.minVramGb"}
	}

	prep.project = project
	prep.template = template
	prep.resource = resource
	prep.execution = execution
	prep.budget = budget
	prep.scheduling = scheduling
	prep.primary = choosePrimary(prep.estimates)
	prep.hold = s.requestedHold(prep)
	return prep, nil
}

func (s *Service) spentToday(projectID string, now time.Time) float64 {
	var spent float64
	for _, entry := range s.ledger.Entries(projectID, 0) {
		if entry.Kind == ledger.KindCapture && sameDay(entry.At, now) {
			spent += entry.Amount
		}
	}
	return round3(spent)
}

func (s *Service) requestedHold(prep prepared) float64 {
	profile := s.catalog.QOSProfile(prep.scheduling.QOS)
	var maxCost float64
	for _, estimate := range prep.estimates {
		if !estimate.FitsVRAM {
			continue
		}
		spec, ok := s.catalog.GPU(estimate.GPU)
		if !ok {
			continue
		}
		rate := spec.RatePerMinute * profile.Multiplier
		cost := rate*float64(prep.execution.MaxRuntimeMinutes) + rate*prep.template.DeployMinutes + 0.05
		if cost > maxCost {
			maxCost = cost
		}
	}
	if maxCost <= 0 {
		maxCost = prep.primary.TotalCredits
	}
	if prep.budget.MaxCredits > 0 && maxCost > prep.budget.MaxCredits {
		maxCost = prep.budget.MaxCredits
	}
	return round3(maxCost)
}

func choosePrimary(estimates []domain.CostEstimate) domain.CostEstimate {
	for _, estimate := range estimates {
		if estimate.FitsVRAM {
			return estimate
		}
	}
	return estimates[0]
}

// Submit creates the job, requests the credit hold and enqueues it.
func (s *Service) Submit(req SubmitRequest, locales ...i18n.Locale) (*JobView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	locale := s.locale(locales)
	if req.Actor == "" {
		req.Actor = strings.TrimSpace(req.SubmittedBy)
	}

	prep, err := s.prepare(req.QuoteRequest)
	if err != nil {
		return nil, err
	}
	now := s.now()
	actor := strings.TrimSpace(req.SubmittedBy)
	if actor == "" {
		actor = "user_demo"
	}
	name := strings.TrimSpace(req.DisplayName)
	if name == "" {
		name = s.localizedTemplate(prep.template, locale).Name
	}
	job := &domain.Job{
		ID: domain.NewID("job"), ProjectID: prep.project.ID, TemplateID: prep.template.ID,
		SubmittedBy: actor, DisplayName: name, Inputs: req.Inputs,
		Execution: prep.execution, Resource: prep.resource, Budget: prep.budget,
		Scheduling: prep.scheduling, State: domain.StateDraft, CreatedAt: now,
		Estimate: prep.primary, RequestedHold: prep.hold,
		Labels: map[string]string{"category": prep.template.Category},
	}
	if err := job.ApplyTransition(domain.TransitionInput{
		To: domain.StateValidating, ReasonCode: domain.ReasonSubmitted, Actor: actor, At: now,
	}); err != nil {
		return nil, err
	}
	if err := s.repo.SaveJob(job); err != nil {
		return nil, err
	}
	s.emit(domain.EventJobCreated, job, actor, "event.job.created", nil)

	if _, err := s.ledger.Hold(job.ProjectID, job.ID, prep.hold, "ledger.hold.estimate", now); err != nil {
		job.Claim.LastReasonCode = domain.ReasonBudgetInsufficient
		job.Claim.LastMessage = "insufficient available credits"
		job.Claim.LastAction = "reason.insufficient_credits.action"
		if err := job.ApplyTransition(domain.TransitionInput{
			To: domain.StateWaitingBudget, ReasonCode: domain.ReasonBudgetInsufficient,
			Actor: s.actor, At: now,
		}); err != nil {
			return nil, err
		}
		if err := s.repo.SaveJob(job); err != nil {
			return nil, err
		}
		s.emit(domain.EventJobFailed, job, s.actor, "reason.insufficient_credits.message", nil)
		return s.jobViewLocked(job, now, locale)
	}

	job.HoldCredits = prep.hold
	if err := job.ApplyTransition(domain.TransitionInput{
		To: domain.StateQueued, ReasonCode: domain.ReasonBudgetHeld, Actor: s.actor, At: now,
		CreditEffect: fmt.Sprintf("reserved %.3f", prep.hold),
	}); err != nil {
		return nil, err
	}
	if err := s.repo.SaveJob(job); err != nil {
		return nil, err
	}
	s.emit(domain.EventJobQueued, job, s.actor, "event.job.queued", map[string]any{
		"holdCredits": prep.hold,
	})
	return s.jobViewLocked(job, now, locale)
}

// Translate exposes the platform copy catalog to the transport layer.
func (s *Service) Translate(locale i18n.Locale, key string, params map[string]string) string {
	return s.bundle.T(locale, key, params)
}

// HasTranslation reports whether a copy key exists.
func (s *Service) HasTranslation(key string) bool { return s.bundle.Has(key) }

// Grant seeds a wallet. It exists for bootstrap and tests.
func (s *Service) Grant(projectID string, amount float64, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.ledger.Grant(projectID, amount, note, s.now())
	return err
}

// EnsureWorkspace creates a user's personal project once. It grants the
// starting credits only when the wallet does not exist, so restarts are safe.
func (s *Service) EnsureWorkspace(projectID, name, ownerID, displayName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.repo.Project(projectID); ok {
		return nil
	}
	if displayName == "" {
		displayName = ownerID
	}
	project := &domain.Project{
		ID: projectID, Visibility: domain.VisibilityPrivate, TenantID: "tenant_default", Name: name,
		OwnerID: ownerID, Members: []domain.Member{{UserID: ownerID, Name: displayName, Role: domain.RoleOwner}},
		DailyCreditLimit: 100, ConcurrencyLimit: 2,
		AllowedGPUs: []domain.GPUModel{domain.GPUT4, domain.GPUL4, domain.GPUA100, domain.GPUG4},
		DefaultQOS:  domain.QOSStandard, RetentionDays: 7, CreatedAt: s.now(),
	}
	if err := s.repo.CreateProject(project); err != nil {
		return err
	}
	if _, ok := s.ledger.Wallet(projectID); !ok {
		if _, err := s.ledger.Grant(projectID, 100, "ledger.grant", s.now()); err != nil {
			return err
		}
	}
	return nil
}

// AddProjectMember grants a user access to a private project. Only the owner
// may manage collaborators.
func (s *Service) AddProjectMember(projectID, actor, username, displayName string) (*domain.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	project, ok := s.repo.Project(projectID)
	if !ok {
		return nil, ErrNotFound
	}
	if project.OwnerID != actor {
		return nil, ErrForbidden
	}
	if project.Visibility != domain.VisibilityPrivate {
		return nil, ErrProjectNotPrivate
	}
	username = strings.ToLower(strings.TrimSpace(username))
	if username == "" || username == project.OwnerID {
		return nil, &ValidationError{Code: "member_invalid", Field: "username"}
	}
	for _, member := range project.Members {
		if member.UserID == username {
			return project, nil
		}
	}
	if displayName == "" {
		displayName = username
	}
	if err := s.repo.UpdateProject(projectID, func(candidate *domain.Project) error {
		candidate.Members = append(candidate.Members, domain.Member{
			UserID: username, Name: displayName, Role: domain.RoleMember,
		})
		return nil
	}); err != nil {
		return nil, err
	}
	updated, _ := s.repo.Project(projectID)
	return updated, nil
}

// RemoveProjectMember revokes a collaborator's access.
func (s *Service) RemoveProjectMember(projectID, actor, username string) (*domain.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	project, ok := s.repo.Project(projectID)
	if !ok {
		return nil, ErrNotFound
	}
	if project.OwnerID != actor {
		return nil, ErrForbidden
	}
	username = strings.ToLower(strings.TrimSpace(username))
	if username == project.OwnerID {
		return nil, &ValidationError{Code: "member_invalid", Field: "username"}
	}
	if err := s.repo.UpdateProject(projectID, func(candidate *domain.Project) error {
		members := make([]domain.Member, 0, len(candidate.Members))
		for _, member := range candidate.Members {
			if member.UserID != username {
				members = append(members, member)
			}
		}
		candidate.Members = members
		return nil
	}); err != nil {
		return nil, err
	}
	updated, _ := s.repo.Project(projectID)
	return updated, nil
}

// Wallets returns every wallet for platform credit accounting.
func (s *Service) Wallets() []ledger.Wallet {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ledger.Wallets()
}

// AdjustCredits adds or removes credits from a wallet. Only admin endpoints call
// this; reserved and spent credits are never clawed back.
func (s *Service) AdjustCredits(projectID string, delta float64, note string) (ledger.Wallet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if round3(delta) == 0 {
		return ledger.Wallet{}, &ValidationError{Code: "credit_delta_invalid", Field: "delta"}
	}
	if _, err := s.ledger.Adjust(projectID, delta, note, s.now()); err != nil {
		if errors.Is(err, ledger.ErrInsufficientCredits) {
			return ledger.Wallet{}, &ValidationError{Code: "credit_insufficient", Field: "delta"}
		}
		return ledger.Wallet{}, err
	}
	wallet, _ := s.ledger.Wallet(projectID)
	return wallet, nil
}

// ProjectPatch carries optional project edits.
type ProjectPatch struct {
	Name        *string
	Description *string
	Visibility  *domain.Visibility
}

// CreateUserProject creates a public or private project owned by the caller.
// A new project starts with the same 100-credit onboarding grant as a personal
// workspace so it is immediately usable.
func (s *Service) CreateUserProject(ownerID, name, description string, visibility domain.Visibility) (*domain.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return nil, ErrForbidden
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 {
		return nil, &ValidationError{Code: "project_name_invalid", Field: "name"}
	}
	if len(description) > 500 {
		return nil, &ValidationError{Code: "project_description_invalid", Field: "description"}
	}
	if visibility == "" {
		visibility = domain.VisibilityPrivate
	}
	if visibility != domain.VisibilityPrivate && visibility != domain.VisibilityPublic {
		return nil, &ValidationError{Code: "project_visibility_invalid", Field: "visibility"}
	}
	project := &domain.Project{
		ID: domain.NewID("proj"), Description: strings.TrimSpace(description),
		Visibility: visibility, TenantID: "tenant_default", Name: name,
		OwnerID: ownerID, Members: []domain.Member{{UserID: ownerID, Name: ownerID, Role: domain.RoleOwner}},
		DailyCreditLimit: 100, ConcurrencyLimit: 2,
		AllowedGPUs: []domain.GPUModel{domain.GPUT4, domain.GPUL4, domain.GPUA100, domain.GPUG4},
		DefaultQOS:  domain.QOSStandard, RetentionDays: 7, CreatedAt: s.now(),
	}
	if err := s.repo.CreateProject(project); err != nil {
		return nil, err
	}
	if _, err := s.ledger.Grant(project.ID, 100, "ledger.grant", s.now()); err != nil {
		_ = s.repo.DeleteProject(project.ID)
		return nil, err
	}
	return project.Clone(), nil
}

// UpdateUserProject renames, re-describes or changes visibility. Only the owner
// may modify a project, including platform admins.
func (s *Service) UpdateUserProject(projectID, actor string, patch ProjectPatch) (*domain.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	project, ok := s.repo.Project(projectID)
	if !ok {
		return nil, ErrNotFound
	}
	if project.OwnerID != actor {
		return nil, ErrForbidden
	}
	if patch.Name != nil {
		name := strings.TrimSpace(*patch.Name)
		if name == "" || len(name) > 64 {
			return nil, &ValidationError{Code: "project_name_invalid", Field: "name"}
		}
	}
	if patch.Description != nil && len(*patch.Description) > 500 {
		return nil, &ValidationError{Code: "project_description_invalid", Field: "description"}
	}
	if patch.Visibility != nil && *patch.Visibility != domain.VisibilityPrivate && *patch.Visibility != domain.VisibilityPublic {
		return nil, &ValidationError{Code: "project_visibility_invalid", Field: "visibility"}
	}
	if err := s.repo.UpdateProject(projectID, func(candidate *domain.Project) error {
		if patch.Name != nil {
			candidate.Name = strings.TrimSpace(*patch.Name)
		}
		if patch.Description != nil {
			candidate.Description = strings.TrimSpace(*patch.Description)
		}
		if patch.Visibility != nil {
			candidate.Visibility = *patch.Visibility
		}
		return nil
	}); err != nil {
		return nil, err
	}
	updated, _ := s.repo.Project(projectID)
	return updated, nil
}

// DeleteUserProject removes one of the caller's projects. Projects with active
// jobs must be drained first; finished jobs are removed with the project while
// ledger entries remain for audit.
func (s *Service) DeleteUserProject(projectID, actor string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	project, ok := s.repo.Project(projectID)
	if !ok {
		return ErrNotFound
	}
	if project.OwnerID != actor {
		return ErrForbidden
	}
	if s.repo.ActiveJobCount(projectID) > 0 {
		return ErrProjectBusy
	}
	if err := s.repo.DeleteJobsByProject(projectID); err != nil {
		return err
	}
	return s.repo.DeleteProject(projectID)
}

// CreateProject validates and stores a project.
func (s *Service) CreateProject(project *domain.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if project.CreatedAt.IsZero() {
		project.CreatedAt = s.now()
	}
	if project.DefaultQOS == "" {
		project.DefaultQOS = domain.QOSStandard
	}
	if project.ConcurrencyLimit <= 0 {
		project.ConcurrencyLimit = 2
	}
	return s.repo.CreateProject(project)
}

func (s *Service) emit(eventType string, job *domain.Job, actor, messageKey string, data map[string]any) {
	if job != nil {
		if data == nil {
			data = map[string]any{}
		}
		data["actor"] = actor
		data["state"] = string(job.State)
	}
	event := domain.Event{
		ID: domain.NewID("evt"), Type: eventType, At: s.now(),
		JobID: jobID(job), ProjectID: projectID(job), MessageKey: messageKey, Data: data,
	}
	s.repo.AppendEvent(event)
	if s.broker != nil {
		s.broker.Publish(event)
	}
}

func jobID(job *domain.Job) string {
	if job == nil {
		return ""
	}
	return job.ID
}

func projectID(job *domain.Job) string {
	if job == nil {
		return ""
	}
	return job.ProjectID
}

// Tick advances the control plane by one simulated step. It is safe to call
// concurrently with API reads thanks to the service lock.
func (s *Service) Tick(ctx context.Context) (TickReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ticks++
	now := s.now()
	report := TickReport{Tick: s.ticks}

	if err := s.reapOrphans(ctx); err != nil {
		return report, err
	}
	if err := s.resumeWaitingBudget(now, &report); err != nil {
		return report, err
	}
	if err := s.settleLeases(ctx, now, &report); err != nil {
		return report, err
	}
	if err := s.advanceActive(ctx, now, &report); err != nil {
		return report, err
	}
	if err := s.claimQueued(ctx, now, &report); err != nil {
		return report, err
	}
	return report, nil
}

// TickReport summarizes one scheduling cycle for logs and tests.
type TickReport struct {
	Tick      uint64 `json:"tick"`
	Claimed   int    `json:"claimed"`
	Completed int    `json:"completed"`
	Failed    int    `json:"failed"`
	Expired   int    `json:"expired"`
	Queued    int    `json:"queued"`
}

// helper: round a credit amount to millicredits.
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

func containsGPU(models []domain.GPUModel, target domain.GPUModel) bool {
	for _, model := range models {
		if model == target {
			return true
		}
	}
	return false
}
