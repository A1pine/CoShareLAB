// Package scheduler turns queued jobs into ordered plans and executes the
// claim protocol. It deliberately does not touch credits or job state: the app
// layer applies both, so scheduling stays testable without money.
package scheduler

import (
	"math/rand"
	"sort"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/priority"
	"github.com/cosharelab/cosharelab/internal/provider"
)

// Config wires the pure scheduling engine.
type Config struct {
	Catalog          *domain.Catalog
	Provider         provider.Adapter
	LeaseTTL         time.Duration
	BackfillGap      time.Duration
	MaxClaimsPerTick int
	Rand             *rand.Rand
	Clock            func() time.Time
}

// Engine implements ranking and the claim policy.
type Engine struct {
	catalog   *domain.Catalog
	provider  provider.Adapter
	clock     func() time.Time
	leaseTTL  time.Duration
	gap       time.Duration
	maxClaims int
	rng       *rand.Rand
}

// New is the scheduler factory.
func New(cfg Config) *Engine {
	leaseTTL := cfg.LeaseTTL
	if leaseTTL <= 0 {
		leaseTTL = 45 * time.Second
	}
	gap := cfg.BackfillGap
	if gap <= 0 {
		gap = 8 * time.Minute
	}
	maxClaims := cfg.MaxClaimsPerTick
	if maxClaims <= 0 {
		maxClaims = 4
	}
	rng := cfg.Rand
	if rng == nil {
		rng = rand.New(rand.NewSource(1))
	}
	catalog := cfg.Catalog
	if catalog == nil {
		catalog = domain.DefaultCatalog()
	}
	clock := cfg.Clock
	if clock == nil {
		clock = time.Now
	}
	return &Engine{catalog: catalog, provider: cfg.Provider, clock: clock,
		leaseTTL: leaseTTL, gap: gap, maxClaims: maxClaims, rng: rng}
}

// LeaseTTL exposes the configured confirmation window.
func (e *Engine) LeaseTTL() time.Duration { return e.leaseTTL }

// MaxClaimsPerTick exposes the claim budget.
func (e *Engine) MaxClaimsPerTick() int { return e.maxClaims }

// PlanRequest is the input for one queue evaluation.
type PlanRequest struct {
	Jobs     []*domain.Job
	Projects map[string]*domain.Project
	Stock    map[domain.GPUModel]int
	// Usage maps user ID to exponentially decayed recent credits.
	Usage map[string]float64
	Now   time.Time
}

// Plan is one ranked queue row with its explanation.
type Plan struct {
	Job              *domain.Job
	Rank             priority.Breakdown
	Position         int
	Candidates       []domain.GPUModel
	Reason           Reason
	WaitLowMinutes   int
	WaitHighMinutes  int
	Eligible         bool
	EstimatedMinutes float64
}

// Reason is a pending explanation identified by stable i18n keys.
type Reason struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params,omitempty"`
}

// MessageKey is the localized explanation key.
func (r Reason) MessageKey() string { return "reason." + r.Code + ".message" }

// ActionKey is the localized next-action key.
func (r Reason) ActionKey() string { return "reason." + r.Code + ".action" }

// Plan ranks jobs and explains each position.
func (e *Engine) Plan(req PlanRequest) []Plan {
	now := req.Now
	if now.IsZero() {
		now = time.Now()
	}
	median := medianUsage(req.Usage)
	plans := make([]Plan, 0, len(req.Jobs))

	for _, job := range req.Jobs {
		if job.State != domain.StateQueued && job.State != domain.StateWaitingBudget {
			continue
		}
		project := req.Projects[job.ProjectID]
		candidates, available := e.candidates(job, project, req.Stock)
		estimate := job.Estimate.RuntimeMinutes
		if estimate <= 0 {
			estimate = e.templateMinutes(job)
		}

		fit := 0.0
		if len(available) > 0 {
			spec, _ := e.catalog.GPU(available[0])
			required := job.Resource.MinVRAMGB
			if template, ok := e.catalog.Template(job.TemplateID); ok && template.MinVRAMGB > required {
				required = template.MinVRAMGB
			}
			fit = priority.CapabilityFit(spec.VramGB, required, spec.SuccessRate)
		}

		recent := req.Usage[job.SubmittedBy]
		backfill := priority.BackfillFit(estimate, e.gap.Minutes())

		rank := priority.Compute(priority.Input{
			Now:                now,
			QueueEnteredAt:     queueAnchor(job),
			Deadline:           job.Scheduling.Deadline,
			QOSScore:           e.catalog.QOSProfile(job.Scheduling.QOS).PriorityScore,
			RecentUsageCredits: recent,
			MedianUsageCredits: median,
			EstimatedMinutes:   estimate,
			MaxRuntimeMinutes:  float64(job.Execution.MaxRuntimeMinutes),
			CapabilityFit:      fit,
			BackfillFit:        backfill,
		})

		plan := Plan{
			Job: job, Rank: rank, Candidates: candidates,
			WaitLowMinutes: job.Estimate.WaitLowMinutes, WaitHighMinutes: job.Estimate.WaitHighMinutes,
			Eligible:         len(available) > 0,
			EstimatedMinutes: estimate,
		}
		if len(available) > 0 {
			plan.WaitLowMinutes = minWait(e.catalog, available, true)
			plan.WaitHighMinutes = minWait(e.catalog, available, false)
		}
		plans = append(plans, plan)
	}

	sort.SliceStable(plans, func(i, j int) bool {
		if plans[i].Rank.Total != plans[j].Rank.Total {
			return plans[i].Rank.Total > plans[j].Rank.Total
		}
		left, right := queueAnchor(plans[i].Job), queueAnchor(plans[j].Job)
		if !left.Equal(right) {
			return left.Before(right)
		}
		return plans[i].Job.ID < plans[j].Job.ID
	})

	for i := range plans {
		plans[i].Position = i + 1
		plans[i].Reason = e.explain(plans[i])
	}
	return plans
}

func (e *Engine) explain(plan Plan) Reason {
	job := plan.Job
	if job.State == domain.StateWaitingBudget {
		return Explain(domain.ReasonBudgetInsufficient)
	}
	if !plan.Eligible {
		if len(plan.Candidates) > 0 {
			return Explain(domain.ReasonInventoryEmpty)
		}
		return Explain(domain.ReasonIneligible)
	}
	if job.Claim.LastReasonCode != "" {
		reason := Explain(job.Claim.LastReasonCode)
		if reason.Code != domain.ReasonInventoryEmpty || plan.Position > 1 {
			return reason
		}
	}
	if plan.Position > 1 {
		return Reason{Code: "high_priority_ahead"}
	}
	return Reason{Code: "ready"}
}

// candidates returns the full ordered candidate list and the subset currently
// in stock. The full list is useful for explaining permanent ineligibility.
func (e *Engine) candidates(job *domain.Job, project *domain.Project, stock map[domain.GPUModel]int) ([]domain.GPUModel, []domain.GPUModel) {
	required := job.Resource.MinVRAMGB
	template, hasTemplate := e.catalog.Template(job.TemplateID)
	if hasTemplate && template.MinVRAMGB > required {
		required = template.MinVRAMGB
	}

	preference := append([]domain.GPUModel(nil), job.Resource.GPUPreference...)
	if len(preference) == 0 && hasTemplate {
		preference = append(preference, template.DefaultGPUs...)
	}
	if job.Resource.AllowFallback {
		for _, fallback := range []domain.GPUModel{domain.GPUT4, domain.GPUL4} {
			if !contains(preference, fallback) {
				preference = append(preference, fallback)
			}
		}
	}

	seen := make(map[domain.GPUModel]bool, len(preference))
	all := make([]domain.GPUModel, 0, len(preference))
	available := make([]domain.GPUModel, 0, len(preference))
	for _, model := range preference {
		if seen[model] {
			continue
		}
		seen[model] = true
		spec, ok := e.catalog.GPU(model)
		if !ok {
			continue
		}
		if spec.VramGB < required {
			continue
		}
		if project != nil && !project.AllowsGPU(model) {
			continue
		}
		all = append(all, model)
		if stock == nil {
			available = append(available, model)
			continue
		}
		if stock[model] > 0 {
			available = append(available, model)
		}
	}
	return all, available
}

func (e *Engine) templateMinutes(job *domain.Job) float64 {
	template, ok := e.catalog.Template(job.TemplateID)
	if !ok {
		return 30
	}
	return template.BaseMinutes
}

func medianUsage(usage map[string]float64) float64 {
	if len(usage) == 0 {
		return 0
	}
	values := make([]float64, 0, len(usage))
	for _, credits := range usage {
		values = append(values, credits)
	}
	sort.Float64s(values)
	mid := len(values) / 2
	if len(values)%2 == 0 {
		return (values[mid-1] + values[mid]) / 2
	}
	return values[mid]
}

func queueAnchor(job *domain.Job) time.Time {
	if !job.QueueEnteredAt.IsZero() {
		return job.QueueEnteredAt
	}
	return job.CreatedAt
}

func contains(models []domain.GPUModel, target domain.GPUModel) bool {
	for _, model := range models {
		if model == target {
			return true
		}
	}
	return false
}

func minWait(catalog *domain.Catalog, models []domain.GPUModel, low bool) int {
	result := -1
	for _, model := range models {
		spec, ok := catalog.GPU(model)
		if !ok {
			continue
		}
		value := spec.WaitHighMinutes
		if low {
			value = spec.WaitLowMinutes
		}
		if result == -1 || (low && value < result) || (!low && value > result) {
			result = value
		}
	}
	if result == -1 {
		return 0
	}
	return result
}

// Explain normalizes a reason code. Copy lives in the i18n bundle so the
// console can render it in the active language.
func Explain(code string) Reason {
	if code == "" {
		code = "ready"
	}
	return Reason{Code: code}
}
