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

// Reason is a pending explanation with a concrete next action.
type Reason struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Action  string `json:"action"`
}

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
		return Reason{
			Code:    "high_priority_ahead",
			Message: "前方有更高优先级的任务，正在按优先级等待",
			Action:  "继续等待，或扩大 GPU 候选范围以缩短排队",
		}
	}
	return Reason{Code: "ready", Message: "资源满足，下一次调度将立即申请 GPU", Action: "无需操作"}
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

// Explain maps a stable reason code to user-facing copy and a next action.
func Explain(code string) Reason {
	reasons := map[string]Reason{
		domain.ReasonBudgetInsufficient: {
			Code: domain.ReasonBudgetInsufficient, Message: "可用积分不足，任务尚未进入抢卡",
			Action: "充值或降低预算上限后重试",
		},
		domain.ReasonInventoryEmpty: {
			Code: domain.ReasonInventoryEmpty, Message: "候选 GPU 当前没有空闲库存",
			Action: "继续等待，或扩大候选范围 / 启用 T4 保底",
		},
		domain.ReasonAccountConflict: {
			Code: domain.ReasonAccountConflict, Message: "同账号已占用该型号 GPU（412），正在换账号或型号",
			Action: "通常会在下次重试自动恢复",
		},
		domain.ReasonIneligible: {
			Code: domain.ReasonIneligible, Message: "当前账号没有该 GPU 的资格，或显存不满足需求",
			Action: "改用有资格的型号，或联系管理员检查账号权益",
		},
		domain.ReasonQuotaExhausted: {
			Code: domain.ReasonQuotaExhausted, Message: "账号配额已用完",
			Action: "明天再试，或改用团队托管额度",
		},
		domain.ReasonProviderTimeout: {
			Code: domain.ReasonProviderTimeout, Message: "控制连接超时，远端任务可能仍在运行",
			Action: "平台会先查询任务状态，不会立即重开",
		},
		domain.ReasonBalanceExhausted: {
			Code: domain.ReasonBalanceExhausted, Message: "账号外部额度不足，已退回预留积分",
			Action: "连接其他账号或等待额度重置",
		},
		domain.ReasonLeaseExpired: {
			Code: domain.ReasonLeaseExpired, Message: "45 秒内未确认启动，已释放该 GPU",
			Action: "重新进入队列，等待下一次申请",
		},
		domain.ReasonReclaimed: {
			Code: domain.ReasonReclaimed, Message: "机器被平台回收，可从最近 Checkpoint 继续",
			Action: "点击重试，平台会从断点恢复",
		},
		domain.ReasonMaxWaitExceeded: {
			Code: domain.ReasonMaxWaitExceeded, Message: "已达到最长等待时间",
			Action: "延长时间、扩大候选范围，或改为低峰时段",
		},
		domain.ReasonValidationFailed: {
			Code: domain.ReasonValidationFailed, Message: "任务参数未通过预检",
			Action: "按提示修改命令、输入或显存需求",
		},
		"high_priority_ahead": {
			Code: "high_priority_ahead", Message: "前方有更高优先级的任务",
			Action: "继续等待，或提高服务档位",
		},
		"ready": {Code: "ready", Message: "资源满足，即将申请 GPU", Action: "无需操作"},
	}
	if reason, ok := reasons[code]; ok {
		return reason
	}
	return Reason{Code: code, Message: "正在等待可调度的资源", Action: "继续等待"}
}
