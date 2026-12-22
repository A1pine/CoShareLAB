package app

import (
	"context"
	"strconv"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/i18n"
	"github.com/cosharelab/cosharelab/internal/ledger"
	"github.com/cosharelab/cosharelab/internal/priority"
	"github.com/cosharelab/cosharelab/internal/provider"
	"github.com/cosharelab/cosharelab/internal/scheduler"
	"github.com/cosharelab/cosharelab/internal/store"
)

// ReasonView is a pending explanation rendered in the requested language.
type ReasonView struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Action  string            `json:"action"`
	Params  map[string]string `json:"params,omitempty"`
}

// TransitionView is an audit record plus its localized sentence.
type TransitionView struct {
	From         domain.State `json:"from"`
	To           domain.State `json:"to"`
	ReasonCode   string       `json:"reasonCode"`
	Actor        string       `json:"actor"`
	At           time.Time    `json:"at"`
	SessionID    string       `json:"sessionId,omitempty"`
	AttemptID    string       `json:"attemptId,omitempty"`
	CreditEffect string       `json:"creditEffect,omitempty"`
	MessageKey   string       `json:"messageKey"`
	Message      string       `json:"message"`
}

// JobView is the complete, self-explanatory projection of a job.
type JobView struct {
	ID             string       `json:"id"`
	ProjectID      string       `json:"projectId"`
	TemplateID     string       `json:"templateId"`
	DisplayName    string       `json:"displayName"`
	SubmittedBy    string       `json:"submittedBy"`
	State          domain.State `json:"state"`
	StateKey       string       `json:"stateKey"`
	StateMessage   string       `json:"stateMessage"`
	CreatedAt      time.Time    `json:"createdAt"`
	StateChangedAt time.Time    `json:"stateChangedAt"`
	QueueEnteredAt time.Time    `json:"queueEnteredAt"`
	CompletedAt    *time.Time   `json:"completedAt,omitempty"`

	Inputs     []domain.InputRef     `json:"inputArtifacts"`
	Execution  domain.Execution      `json:"execution"`
	Resource   domain.ResourcePolicy `json:"resource"`
	Budget     domain.BudgetPolicy   `json:"budget"`
	Scheduling domain.SchedulePolicy `json:"scheduling"`

	Estimate    domain.CostEstimate   `json:"estimate"`
	Candidates  []domain.CostEstimate `json:"candidateEstimates"`
	Attempts    []*domain.Attempt     `json:"attempts"`
	Transitions []TransitionView      `json:"transitions"`
	Claim       domain.ClaimReport    `json:"claim"`

	Progress         float64 `json:"progress"`
	SmokeProgress    float64 `json:"smokeProgress"`
	RemainingMinutes float64 `json:"remainingMinutes"`
	HoldCredits      float64 `json:"holdCredits"`
	SpentCredits     float64 `json:"spentCredits"`
	RequestedHold    float64 `json:"requestedHold"`

	QueuePosition int                 `json:"queuePosition"`
	Priority      *priority.Breakdown `json:"priority,omitempty"`
	PendingReason *ReasonView         `json:"pendingReason,omitempty"`
	Session       *domain.Session     `json:"session,omitempty"`
	Wallet        ledger.Wallet       `json:"wallet"`
	NextAction    string              `json:"nextAction"`
	CheckpointAt  *time.Time          `json:"checkpointAt,omitempty"`
	Labels        map[string]string   `json:"labels,omitempty"`
}

// QueueItem is the compact row used by the queue and workbench.
type QueueItem struct {
	JobID             string             `json:"jobId"`
	ProjectID         string             `json:"projectId"`
	DisplayName       string             `json:"displayName"`
	SubmittedBy       string             `json:"submittedBy"`
	State             domain.State       `json:"state"`
	StateKey          string             `json:"stateKey"`
	StateMessage      string             `json:"stateMessage"`
	Position          int                `json:"position"`
	QOS               domain.QOS         `json:"qos"`
	Deadline          *time.Time         `json:"deadline,omitempty"`
	Candidates        []domain.GPUModel  `json:"candidates"`
	Priority          priority.Breakdown `json:"priority"`
	Reason            ReasonView         `json:"pendingReason"`
	WaitLowMinutes    int                `json:"waitLowMinutes"`
	WaitHighMinutes   int                `json:"waitHighMinutes"`
	EstimatedCredits  float64            `json:"estimatedCredits"`
	HoldCredits       float64            `json:"holdCredits"`
	Progress          float64            `json:"progress"`
	CreatedAt         time.Time          `json:"createdAt"`
	QueueEnteredAt    time.Time          `json:"queueEnteredAt"`
	Attempts          int                `json:"attempts"`
	MaxRuntimeMinutes int                `json:"maxRuntimeMinutes"`
	Checkpointable    bool               `json:"checkpointable"`
	Preemptible       bool               `json:"preemptible"`
}

// GPUView is a catalog row plus live stock.
type GPUView struct {
	domain.GPUSpec
	Stock int `json:"stock"`
}

// EventView is a localized control-plane event.
type EventView struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"`
	At        time.Time      `json:"at"`
	JobID     string         `json:"jobId,omitempty"`
	ProjectID string         `json:"projectId,omitempty"`
	Message   string         `json:"message"`
	Data      map[string]any `json:"data,omitempty"`
}

// Overview is the workbench aggregate.
type Overview struct {
	Project     *domain.Project    `json:"project"`
	Wallet      ledger.Wallet      `json:"wallet"`
	Wallets     []ledger.Wallet    `json:"wallets"`
	Queue       []QueueItem        `json:"queue"`
	Active      []JobView          `json:"active"`
	Recent      []JobView          `json:"recent"`
	GPUs        []GPUView          `json:"gpus"`
	Inventory   provider.Inventory `json:"inventory"`
	Stats       store.Stats        `json:"stats"`
	LedgerTail  []ledger.Entry     `json:"ledgerTail"`
	Tick        uint64             `json:"tick"`
	StepSeconds float64            `json:"stepSeconds"`
	UsageToday  float64            `json:"usageTodayCredits"`
}

// LedgerView is a reconciled wallet plus its newest entries.
type LedgerView struct {
	Wallet      ledger.Wallet  `json:"wallet"`
	Entries     []ledger.Entry `json:"entries"`
	Reconciled  bool           `json:"reconciled"`
	Outstanding float64        `json:"outstandingReserved"`
}

// AdminView is the operator console aggregate.
type AdminView struct {
	Inventory provider.Inventory `json:"inventory"`
	Sessions  []*domain.Session  `json:"sessions"`
	Stats     store.Stats        `json:"stats"`
	Connected bool               `json:"connected"`
}

// Health is the liveness payload.
type Health struct {
	Status      string  `json:"status"`
	Ticks       uint64  `json:"ticks"`
	StepSeconds float64 `json:"stepSeconds"`
	Jobs        int     `json:"jobs"`
	Provider    string  `json:"provider"`
}

// Projects returns all projects.
func (s *Service) Projects() []*domain.Project {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.repo.Projects()
}

// Templates returns the task catalog with localized copy.
func (s *Service) Templates(locales ...i18n.Locale) []domain.Template {
	locale := s.locale(locales)
	templates := s.catalog.Templates()
	out := make([]domain.Template, 0, len(templates))
	for _, template := range templates {
		out = append(out, s.localizedTemplate(template, locale))
	}
	return out
}

// GPUs returns the GPU catalog with live stock and localized copy.
func (s *Service) GPUs(locales ...i18n.Locale) []GPUView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.gpusLocked(s.locale(locales))
}

func (s *Service) gpusLocked(locale i18n.Locale) []GPUView {
	inventory, err := s.provider.Inventory(context.Background())
	stock := map[domain.GPUModel]int{}
	if err == nil {
		stock = inventory.Stock
	}
	specs := s.catalog.GPUs()
	out := make([]GPUView, 0, len(specs))
	for _, spec := range specs {
		out = append(out, GPUView{GPUSpec: s.localizedGPU(spec, locale), Stock: stock[spec.Model]})
	}
	return out
}

// Jobs returns job views, newest first, optionally filtered by project.
func (s *Service) Jobs(projectID string, locales ...i18n.Locale) []JobView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	locale := s.locale(locales)
	now := s.now()
	jobs := s.repo.Jobs()
	if projectID != "" {
		filtered := make([]*domain.Job, 0, len(jobs))
		for _, job := range jobs {
			if job.ProjectID == projectID {
				filtered = append(filtered, job)
			}
		}
		jobs = filtered
	}
	return s.buildViewsLocked(jobs, now, locale)
}

// Job returns one job view.
func (s *Service) Job(id string, locales ...i18n.Locale) (*JobView, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	job, ok := s.repo.Job(id)
	if !ok {
		return nil, ErrNotFound
	}
	return s.jobViewLocked(job, s.now(), s.locale(locales))
}

// Queue returns the current ranked queue.
func (s *Service) Queue(locales ...i18n.Locale) []QueueItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.queueLocked(s.now(), s.locale(locales))
}

func (s *Service) queueLocked(now time.Time, locale i18n.Locale) []QueueItem {
	jobs := s.repo.Jobs()
	projects := s.projectsLocked()
	stock := s.stockLocked()
	plans := s.engine.Plan(scheduler.PlanRequest{
		Jobs: jobs, Projects: projects, Stock: stock,
		Usage: s.usageByUser(jobs, now), Now: now,
	})
	items := make([]QueueItem, 0, len(plans))
	for _, plan := range plans {
		job := plan.Job
		reason := s.reasonView(locale, plan.Reason)
		items = append(items, QueueItem{
			JobID: job.ID, ProjectID: job.ProjectID, DisplayName: job.DisplayName,
			SubmittedBy: job.SubmittedBy, State: job.State, StateKey: job.State.MessageKey(),
			StateMessage: s.bundle.T(locale, job.State.MessageKey(), nil),
			Position:     plan.Position, QOS: job.Scheduling.QOS, Deadline: job.Scheduling.Deadline,
			Candidates: plan.Candidates, Priority: plan.Rank, Reason: reason,
			WaitLowMinutes: plan.WaitLowMinutes, WaitHighMinutes: plan.WaitHighMinutes,
			EstimatedCredits: job.Estimate.HighCredits, HoldCredits: job.HoldCredits,
			Progress: job.Progress, CreatedAt: job.CreatedAt, QueueEnteredAt: job.QueueEnteredAt,
			Attempts: len(job.Attempts), MaxRuntimeMinutes: job.Execution.MaxRuntimeMinutes,
			Checkpointable: job.Checkpointable(), Preemptible: job.Preemptible(),
		})
	}
	return items
}

// Overview returns the workbench data for one project (or the first project).
func (s *Service) Overview(projectID string, locales ...i18n.Locale) (*Overview, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	locale := s.locale(locales)
	now := s.now()
	projects := s.repo.Projects()
	if len(projects) == 0 {
		return nil, ErrNotFound
	}
	if projectID == "" {
		// An empty ID must never fall back to an arbitrary project; callers have
		// to resolve and authorize a concrete project first.
		return nil, ErrForbidden
	}
	var project *domain.Project
	for _, candidate := range projects {
		if candidate.ID == projectID {
			project = candidate
			break
		}
	}
	if project == nil {
		return nil, ErrNotFound
	}
	jobs := s.repo.Jobs()
	views := s.buildViewsLocked(jobs, now, locale)
	active := make([]JobView, 0)
	recent := make([]JobView, 0, 6)
	for _, view := range views {
		if view.ProjectID != project.ID {
			continue
		}
		if view.State.OccupiesResources() {
			active = append(active, view)
		}
		if len(recent) < 6 {
			recent = append(recent, view)
		}
	}
	wallet, _ := s.ledger.Wallet(project.ID)
	queue := s.queueLocked(now, locale)
	projectQueue := make([]QueueItem, 0, len(queue))
	for _, item := range queue {
		if item.ProjectID == project.ID {
			projectQueue = append(projectQueue, item)
		}
	}
	return &Overview{
		Project: project, Wallet: wallet, Wallets: s.ledger.Wallets(),
		Queue: projectQueue, Active: active, Recent: recent,
		GPUs: s.gpusLocked(locale), Stats: s.repo.Stats(),
		LedgerTail: s.localizeEntries(s.ledger.Entries(project.ID, 6), locale),
		Tick:       s.ticks, StepSeconds: s.step.Seconds(),
		UsageToday: usageToday(jobs, now),
	}, nil
}

// Wallet returns one wallet.
func (s *Service) Wallet(projectID string) (ledger.Wallet, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ledger.Wallet(projectID)
}

// Ledger returns the wallet and append-only entries.
func (s *Service) Ledger(projectID string, limit int, locales ...i18n.Locale) (*LedgerView, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	wallet, ok := s.ledger.Wallet(projectID)
	if !ok {
		return nil, ErrNotFound
	}
	locale := s.locale(locales)
	return &LedgerView{
		Wallet: wallet, Entries: s.localizeEntries(s.ledger.Entries(projectID, limit), locale),
		Reconciled:  s.ledger.Reconcile() == nil,
		Outstanding: wallet.Reserved,
	}, nil
}

// Events returns recent control-plane events in the requested language.
func (s *Service) Events(limit int, locales ...i18n.Locale) []EventView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	locale := s.locale(locales)
	events := s.repo.Events(limit)
	out := make([]EventView, 0, len(events))
	for _, event := range events {
		out = append(out, s.localizedEvent(event, locale))
	}
	return out
}

// SubscribeEvents returns a live event stream for SSE transports.
func (s *Service) SubscribeEvents() (<-chan domain.Event, func()) {
	return s.broker.Subscribe()
}

// LocalizedEvent renders one event in the requested language.
func (s *Service) LocalizedEvent(event domain.Event, locales ...i18n.Locale) EventView {
	return s.localizedEvent(event, s.locale(locales))
}

func (s *Service) localizedEvent(event domain.Event, locale i18n.Locale) EventView {
	return EventView{
		ID: event.ID, Type: event.Type, At: event.At, JobID: event.JobID,
		ProjectID: event.ProjectID, Data: event.Data,
		Message: s.bundle.T(locale, event.MessageKey, nil),
	}
}

// Admin returns inventory and live sessions.
func (s *Service) Admin() *AdminView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return &AdminView{
		Inventory: s.inventoryLocked(), Sessions: s.repo.Sessions(),
		Stats: s.repo.Stats(), Connected: true,
	}
}

// Health returns liveness.
func (s *Service) Health() Health {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Health{
		Status: "ok", Ticks: s.ticks, StepSeconds: s.step.Seconds(),
		Jobs: s.repo.Stats().Total, Provider: s.provider.Name(),
	}
}

func (s *Service) buildViewsLocked(jobs []*domain.Job, now time.Time, locale i18n.Locale) []JobView {
	all := s.repo.Jobs()
	plans := s.engine.Plan(scheduler.PlanRequest{
		Jobs: all, Projects: s.projectsLocked(), Stock: s.stockLocked(),
		Usage: s.usageByUser(all, now), Now: now,
	})
	planByID := make(map[string]scheduler.Plan, len(plans))
	for _, plan := range plans {
		planByID[plan.Job.ID] = plan
	}
	sessions := make(map[string]*domain.Session)
	for _, session := range s.repo.Sessions() {
		sessions[session.JobID] = session
	}
	views := make([]JobView, 0, len(jobs))
	for _, job := range jobs {
		views = append(views, s.jobViewFromMaps(job, planByID, sessions, locale))
	}
	return views
}

func (s *Service) jobViewLocked(job *domain.Job, now time.Time, locale i18n.Locale) (*JobView, error) {
	all := s.repo.Jobs()
	plans := s.engine.Plan(scheduler.PlanRequest{
		Jobs: all, Projects: s.projectsLocked(), Stock: s.stockLocked(),
		Usage: s.usageByUser(all, now), Now: now,
	})
	planByID := make(map[string]scheduler.Plan, len(plans))
	for _, plan := range plans {
		planByID[plan.Job.ID] = plan
	}
	sessions := make(map[string]*domain.Session)
	for _, session := range s.repo.Sessions() {
		sessions[session.JobID] = session
	}
	view := s.jobViewFromMaps(job, planByID, sessions, locale)
	return &view, nil
}

func (s *Service) jobViewFromMaps(job *domain.Job, plans map[string]scheduler.Plan, sessions map[string]*domain.Session, locale i18n.Locale) JobView {
	displayName := job.DisplayName
	if displayName == "" {
		if template, ok := s.catalog.Template(job.TemplateID); ok {
			displayName = s.localizedTemplate(template, locale).Name
		}
	}
	transitions := make([]TransitionView, 0, len(job.Transitions))
	for _, transition := range job.Transitions {
		transitions = append(transitions, TransitionView{
			From: transition.From, To: transition.To, ReasonCode: transition.ReasonCode,
			Actor: transition.Actor, At: transition.At, SessionID: transition.SessionID,
			AttemptID: transition.AttemptID, CreditEffect: transition.CreditEffect,
			MessageKey: transition.MessageKey,
			Message:    s.bundle.T(locale, transition.MessageKey, nil),
		})
	}
	view := JobView{
		ID: job.ID, ProjectID: job.ProjectID, TemplateID: job.TemplateID,
		DisplayName: displayName, SubmittedBy: job.SubmittedBy,
		State: job.State, StateKey: job.State.MessageKey(),
		StateMessage: s.bundle.T(locale, job.State.MessageKey(), nil),
		CreatedAt:    job.CreatedAt, StateChangedAt: job.StateChangedAt,
		QueueEnteredAt: job.QueueEnteredAt, CompletedAt: job.CompletedAt,
		Inputs: job.Inputs, Execution: job.Execution, Resource: job.Resource,
		Budget: job.Budget, Scheduling: job.Scheduling, Estimate: job.Estimate,
		Candidates: s.jobEstimates(job), Attempts: job.Attempts,
		Transitions: transitions, Claim: job.Claim,
		Progress: job.Progress, SmokeProgress: job.SmokeProgress,
		HoldCredits: job.HoldCredits, SpentCredits: job.SpentCredits,
		RequestedHold: job.RequestedHold, CheckpointAt: job.CheckpointAt, Labels: job.Labels,
	}
	wallet, _ := s.ledger.Wallet(job.ProjectID)
	view.Wallet = wallet
	if session, ok := sessions[job.ID]; ok {
		view.Session = session
	}
	if plan, ok := plans[job.ID]; ok {
		view.QueuePosition = plan.Position
		rank := plan.Rank
		view.Priority = &rank
		reason := s.reasonView(locale, plan.Reason)
		view.PendingReason = &reason
	}
	if attempt := job.CurrentAttempt(); attempt != nil {
		if attempt.PlannedMinutes > 0 && job.Progress < 1 {
			view.RemainingMinutes = round1(attempt.PlannedMinutes * (1 - job.Progress))
		}
	}
	if view.RemainingMinutes == 0 && job.State == domain.StateQueued {
		view.RemainingMinutes = job.Estimate.RuntimeMinutes
	}
	view.NextAction = s.nextAction(locale, job, view.PendingReason)
	return view
}

func (s *Service) reasonView(locale i18n.Locale, reason scheduler.Reason) ReasonView {
	return ReasonView{
		Code: reason.Code, Params: reason.Params,
		Message: s.bundle.T(locale, reason.MessageKey(), reason.Params),
		Action:  s.bundle.T(locale, reason.ActionKey(), reason.Params),
	}
}

func (s *Service) nextAction(locale i18n.Locale, job *domain.Job, reason *ReasonView) string {
	if job.State == domain.StateQueued && reason != nil && reason.Action != "" {
		return reason.Action
	}
	return s.bundle.T(locale, "next."+string(job.State), nil)
}

func (s *Service) jobEstimates(job *domain.Job) []domain.CostEstimate {
	template, ok := s.catalog.Template(job.TemplateID)
	if !ok {
		return nil
	}
	models := append([]domain.GPUModel(nil), job.Resource.GPUPreference...)
	if job.Resource.AllowFallback {
		for _, fallback := range []domain.GPUModel{domain.GPUT4, domain.GPUL4} {
			if !containsGPU(models, fallback) {
				models = append(models, fallback)
			}
		}
	}
	estimates := make([]domain.CostEstimate, 0, len(models))
	seen := make(map[domain.GPUModel]bool, len(models))
	for _, model := range models {
		if seen[model] {
			continue
		}
		seen[model] = true
		if estimate, err := s.catalog.Estimate(template, model, job.Scheduling.QOS,
			job.Execution.MaxRuntimeMinutes, job.Resource.MinVRAMGB); err == nil {
			estimates = append(estimates, estimate)
		}
	}
	domain.MarkRecommendation(estimates)
	return estimates
}

func (s *Service) localizedTemplate(template domain.Template, locale i18n.Locale) domain.Template {
	key := "template." + template.ID
	template.Name = s.bundle.T(locale, key+".name", nil)
	template.Summary = s.bundle.T(locale, key+".summary", nil)
	template.Category = s.bundle.T(locale, key+".category", nil)
	template.CheckpointHint = s.bundle.T(locale, key+".checkpoint", nil)
	template.OutputHint = s.bundle.T(locale, key+".output", nil)
	for i := range template.InputFormats {
		if inputKey := key + ".input." + strconv.Itoa(i); s.bundle.Has(inputKey) {
			template.InputFormats[i] = s.bundle.T(locale, inputKey, nil)
		}
	}
	failures := make([]domain.Failure, 0, len(template.CommonFailures))
	for _, failure := range template.CommonFailures {
		failureKey := key + ".failure." + failure.Code
		message, action := failure.Message, failure.Action
		if s.bundle.Has(failureKey + ".message") {
			message = s.bundle.T(locale, failureKey+".message", nil)
		}
		if s.bundle.Has(failureKey + ".action") {
			action = s.bundle.T(locale, failureKey+".action", nil)
		}
		failures = append(failures, domain.Failure{Code: failure.Code, Message: message, Action: action})
	}
	template.CommonFailures = failures
	return template
}

func (s *Service) localizedGPU(spec domain.GPUSpec, locale i18n.Locale) domain.GPUSpec {
	key := "gpu." + string(spec.Model)
	if s.bundle.Has(key + ".positioning") {
		spec.Positioning = s.bundle.T(locale, key+".positioning", nil)
	}
	scenarios := make([]string, 0, len(spec.Scenarios))
	for i := range spec.Scenarios {
		scenarioKey := key + ".scenario." + strconv.Itoa(i)
		if s.bundle.Has(scenarioKey) {
			scenarios = append(scenarios, s.bundle.T(locale, scenarioKey, nil))
		} else {
			scenarios = append(scenarios, spec.Scenarios[i])
		}
	}
	spec.Scenarios = scenarios
	return spec
}

func (s *Service) localizeEntries(entries []ledger.Entry, locale i18n.Locale) []ledger.Entry {
	out := make([]ledger.Entry, len(entries))
	copy(out, entries)
	for i := range out {
		if out[i].NoteKey != "" {
			out[i].Note = s.bundle.T(locale, out[i].NoteKey, nil)
		}
	}
	return out
}

func (s *Service) projectsLocked() map[string]*domain.Project {
	projects := make(map[string]*domain.Project)
	for _, project := range s.repo.Projects() {
		projects[project.ID] = project
	}
	return projects
}

func (s *Service) stockLocked() map[domain.GPUModel]int {
	inventory, err := s.provider.Inventory(context.Background())
	if err != nil {
		return nil
	}
	return inventory.Stock
}

func (s *Service) inventoryLocked() provider.Inventory {
	inventory, err := s.provider.Inventory(context.Background())
	if err != nil {
		return provider.Inventory{Stock: map[domain.GPUModel]int{}}
	}
	return inventory
}

func usageToday(jobs []*domain.Job, now time.Time) float64 {
	var total float64
	for _, job := range jobs {
		if job.CompletedAt == nil || !sameDay(*job.CompletedAt, now) {
			continue
		}
		total += job.SpentCredits
	}
	return round3(total)
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }
