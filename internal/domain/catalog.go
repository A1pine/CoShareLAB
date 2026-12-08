package domain

import (
	"fmt"
	"sort"
	"strings"

	"github.com/cosharelab/cosharelab/internal/i18n"
)

// GPUSpec is the product-facing description of an accelerator class. The rate
// is internal credits per simulated minute, already normalized so that a faster
// card can be cheaper overall for the same task.
type GPUSpec struct {
	Model           GPUModel `json:"model"`
	Label           string   `json:"label"`
	VramGB          int      `json:"vramGb"`
	RatePerMinute   float64  `json:"ratePerMinute"`
	SpeedFactor     float64  `json:"speedFactor"`
	SuccessRate     float64  `json:"successRate"`
	WaitLowMinutes  int      `json:"waitLowMinutes"`
	WaitHighMinutes int      `json:"waitHighMinutes"`
	Positioning     string   `json:"positioning"`
	Scenarios       []string `json:"scenarios"`
	DefaultFallback bool     `json:"defaultFallback"`
}

// QOSProfile maps a service tier onto priority, price and runtime policy.
type QOSProfile struct {
	Key               QOS     `json:"key"`
	Label             string  `json:"label"`
	PriorityScore     float64 `json:"priorityScore"`
	Multiplier        float64 `json:"multiplier"`
	MaxRuntimeMinutes int     `json:"maxRuntimeMinutes"`
	Preemptible       bool    `json:"preemptible"`
	Description       string  `json:"description"`
}

// Template is a task recipe: defaults, commands and the hints users need.
type Template struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Category       string     `json:"category"`
	Summary        string     `json:"summary"`
	MinVRAMGB      int        `json:"minVramGb"`
	BaseMinutes    float64    `json:"baseMinutes"`
	DeployMinutes  float64    `json:"deployMinutes"`
	DefaultGPUs    []GPUModel `json:"defaultGpus"`
	SmokeSeconds   int        `json:"smokeSeconds"`
	CheckpointMins int        `json:"checkpointMinutes"`
	DefaultCommand string     `json:"defaultCommand"`
	SmokeCommand   string     `json:"smokeCommand"`
	InputFormats   []string   `json:"inputFormats"`
	CheckpointHint string     `json:"checkpointHint"`
	CommonFailures []Failure  `json:"commonFailures"`
	// OutputHint is shown in the submission review.
	OutputHint string `json:"outputHint"`
}

// Failure is a known template pitfall with the action that resolves it.
type Failure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Action  string `json:"action"`
}

// Catalog is an immutable lookup of GPU classes, QOS tiers and templates.
// It is constructed once at startup through DefaultCatalog.
type Catalog struct {
	gpus      map[GPUModel]GPUSpec
	gpuOrder  []GPUModel
	qos       map[QOS]QOSProfile
	templates map[string]Template
}

// DefaultCatalog returns the V1 product catalog from the design document.
func DefaultCatalog() *Catalog {
	gpus := []GPUSpec{
		{
			Model: GPUT4, Label: "T4", VramGB: 16, RatePerMinute: 0.08, SpeedFactor: 1.0,
			SuccessRate: 0.98, WaitLowMinutes: 0, WaitHighMinutes: 2,
			Positioning: "易获得的保底卡", Scenarios: []string{"Whisper 转写", "轻量超分", "批处理"},
			DefaultFallback: true,
		},
		{
			Model: GPUL4, Label: "L4", VramGB: 24, RatePerMinute: 0.16, SpeedFactor: 0.32,
			SuccessRate: 0.92, WaitLowMinutes: 2, WaitHighMinutes: 8,
			Positioning: "主力卡", Scenarios: []string{"视频模型", "ComfyUI", "Blender"},
		},
		{
			Model: GPUA100, Label: "A100", VramGB: 40, RatePerMinute: 0.42, SpeedFactor: 0.13,
			SuccessRate: 0.61, WaitLowMinutes: 8, WaitHighMinutes: 20,
			Positioning: "高速卡", Scenarios: []string{"长视频", "训练", "复杂二创"},
		},
		{
			Model: GPUG4, Label: "G4", VramGB: 24, RatePerMinute: 0.19, SpeedFactor: 0.55,
			SuccessRate: 0.34, WaitLowMinutes: 15, WaitHighMinutes: 40,
			Positioning: "大显存卡", Scenarios: []string{"大模型", "超大工作流"},
		},
		{
			Model: GPUH100, Label: "H100", VramGB: 80, RatePerMinute: 0.75, SpeedFactor: 0.09,
			SuccessRate: 0.45, WaitLowMinutes: 30, WaitHighMinutes: 60,
			Positioning: "高门槛卡", Scenarios: []string{"特定高端任务"},
		},
	}

	c := &Catalog{
		gpus:      make(map[GPUModel]GPUSpec, len(gpus)),
		gpuOrder:  make([]GPUModel, 0, len(gpus)),
		qos:       make(map[QOS]QOSProfile),
		templates: make(map[string]Template),
	}
	for _, spec := range gpus {
		c.gpus[spec.Model] = spec
		c.gpuOrder = append(c.gpuOrder, spec.Model)
	}

	for _, profile := range []QOSProfile{
		{Key: QOSInteractive, Label: "交互", PriorityScore: 90, Multiplier: 1.35, MaxRuntimeMinutes: 30,
			Description: "短任务、调试与试跑，最快响应"},
		{Key: QOSStandard, Label: "标准", PriorityScore: 68, Multiplier: 1.0, MaxRuntimeMinutes: 180,
			Description: "默认档位，公平排队"},
		{Key: QOSBatch, Label: "批处理", PriorityScore: 42, Multiplier: 0.85, MaxRuntimeMinutes: 720,
			Description: "长任务，适合夜间运行"},
		{Key: QOSOpportunistic, Label: "机会式", PriorityScore: 24, Multiplier: 0.6, MaxRuntimeMinutes: 240,
			Preemptible: true, Description: "积分折扣，可被抢占"},
		{Key: QOSReserved, Label: "预约", PriorityScore: 84, Multiplier: 1.1, MaxRuntimeMinutes: 480,
			Description: "提前预约资源窗口"},
		{Key: QOSUrgent, Label: "加急", PriorityScore: 98, Multiplier: 1.8, MaxRuntimeMinutes: 120,
			Description: "需要项目管理员授权"},
	} {
		c.qos[profile.Key] = profile
	}

	for _, template := range defaultTemplates() {
		c.templates[template.ID] = template
	}
	return c
}

// GPU returns the spec for a model.
func (c *Catalog) GPU(model GPUModel) (GPUSpec, bool) {
	spec, ok := c.gpus[model]
	return spec, ok
}

// GPUs returns all specs in stable product order.
func (c *Catalog) GPUs() []GPUSpec {
	out := make([]GPUSpec, 0, len(c.gpuOrder))
	for _, model := range c.gpuOrder {
		out = append(out, c.gpus[model])
	}
	return out
}

// QOSProfile returns the tier profile, falling back to standard.
func (c *Catalog) QOSProfile(q QOS) QOSProfile {
	if profile, ok := c.qos[q]; ok {
		return profile
	}
	return c.qos[QOSStandard]
}

// ValidQOS reports whether the tier exists.
func (c *Catalog) ValidQOS(q QOS) bool {
	_, ok := c.qos[q]
	return ok
}

// Template returns a template by ID.
func (c *Catalog) Template(id string) (Template, bool) {
	t, ok := c.templates[id]
	return t, ok
}

// Templates returns templates sorted by name for deterministic output.
func (c *Catalog) Templates() []Template {
	out := make([]Template, 0, len(c.templates))
	for _, t := range c.templates {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Estimate produces a quote for one GPU. maxRuntimeMinutes caps the run and is
// reported as an assumption when it binds.
func (c *Catalog) Estimate(template Template, model GPUModel, qos QOS, maxRuntimeMinutes, minVRAM int) (CostEstimate, error) {
	spec, ok := c.gpus[model]
	if !ok {
		return CostEstimate{}, fmt.Errorf("domain: unknown gpu %q", model)
	}
	profile := c.QOSProfile(qos)
	estimate := CostEstimate{
		GPU:             model,
		RuntimeMinutes:  template.BaseMinutes * spec.SpeedFactor,
		DeployMinutes:   template.DeployMinutes,
		RatePerMinute:   spec.RatePerMinute,
		QOSMultiplier:   profile.Multiplier,
		WaitLowMinutes:  spec.WaitLowMinutes,
		WaitHighMinutes: spec.WaitHighMinutes,
		SuccessRate:     spec.SuccessRate,
		FitsVRAM:        spec.VramGB >= template.MinVRAMGB && spec.VramGB >= minVRAM,
	}
	if estimate.RuntimeMinutes <= 0 {
		return CostEstimate{}, fmt.Errorf("domain: template runtime must be positive")
	}
	if maxRuntimeMinutes > 0 && estimate.RuntimeMinutes > float64(maxRuntimeMinutes) {
		estimate.RuntimeMinutes = float64(maxRuntimeMinutes)
		estimate.Assumptions = append(estimate.Assumptions, i18n.NewText(
			fmt.Sprintf("运行时间按最长 %d 分钟截断，实际可能未完成", maxRuntimeMinutes),
			fmt.Sprintf("Runtime capped at %d minutes; the job may not finish", maxRuntimeMinutes)))
	}
	if !estimate.FitsVRAM {
		need := template.MinVRAMGB
		if minVRAM > need {
			need = minVRAM
		}
		estimate.Assumptions = append(estimate.Assumptions, i18n.NewText(
			fmt.Sprintf("%s 显存 %d GB 不满足最低 %d GB", spec.Label, spec.VramGB, need),
			fmt.Sprintf("%s has %d GB VRAM, below the required %d GB", spec.Label, spec.VramGB, need)))
	}

	rate := spec.RatePerMinute * profile.Multiplier
	estimate.ComputeCredits = round3(estimate.RuntimeMinutes * rate)
	estimate.OverheadCredits = round3(template.DeployMinutes * rate)
	estimate.TransferCredits = 0.05
	estimate.TotalCredits = round3(estimate.ComputeCredits + estimate.OverheadCredits + estimate.TransferCredits)
	estimate.LowCredits = round3(estimate.TotalCredits * 0.85)
	estimate.HighCredits = round3(estimate.TotalCredits * 1.15)
	if template.DeployMinutes > 5 {
		estimate.Assumptions = append(estimate.Assumptions, i18n.NewText(
			"首次部署需要下载模型；保持工作区可复用后续部署",
			"The first deployment downloads models; keeping the workspace lets later jobs reuse them"))
	}
	return estimate, nil
}

// Recommend picks the cheapest fitting GPU whose success rate is at least 0.8.
// It preserves the user's preference order as a tie-breaker.
func (c *Catalog) Recommend(estimates []CostEstimate) *CostEstimate {
	var best *CostEstimate
	for i := range estimates {
		e := &estimates[i]
		if !e.FitsVRAM || e.SuccessRate < 0.8 {
			continue
		}
		if best == nil || e.TotalCredits < best.TotalCredits-1e-9 {
			best = e
		}
	}
	return best
}

// ReportRecommendationWith tags exactly one estimate as the recommendation.
func MarkRecommendation(estimates []CostEstimate) {
	for i := range estimates {
		estimates[i].Recommended = false
	}
	var best *CostEstimate
	for i := range estimates {
		e := estimates[i]
		if !e.FitsVRAM || e.SuccessRate < 0.8 {
			continue
		}
		if best == nil || e.TotalCredits < best.TotalCredits-1e-9 ||
			(e.TotalCredits <= best.TotalCredits+1e-9 && e.SuccessRate > best.SuccessRate) {
			best = &estimates[i]
		}
	}
	if best != nil {
		best.Recommended = true
	}
}

// ValidatePreference rejects unknown or duplicate GPU models while preserving
// the user's order.
func (c *Catalog) ValidatePreference(models []GPUModel) error {
	seen := make(map[GPUModel]bool, len(models))
	for _, model := range models {
		if _, ok := c.gpus[model]; !ok {
			return fmt.Errorf("unknown gpu %q", model)
		}
		if seen[model] {
			return fmt.Errorf("duplicate gpu %q", model)
		}
		seen[model] = true
	}
	return nil
}

func round3(v float64) float64 {
	return float64(int64(v*1000+0.5)) / 1000
}

func defaultTemplates() []Template {
	return []Template{
		{
			ID: "video_super_resolution", Name: "视频超分与补帧", Category: "视频",
			Summary:   "把 720p 素材提升到 4K，并可选择补帧到 60fps。",
			MinVRAMGB: 24, BaseMinutes: 58, DeployMinutes: 2.2, SmokeSeconds: 2, CheckpointMins: 10,
			DefaultGPUs:    []GPUModel{GPUL4, GPUA100, GPUT4},
			DefaultCommand: "python run_super_resolution.py --frames solid",
			SmokeCommand:   "python run_super_resolution.py --frames 2",
			InputFormats:   []string{"jpg/png 帧序列", "mp4", "zip"},
			CheckpointHint: "每 10 分钟写入一次分片结果，支持断点续跑",
			OutputHint:     "输出 mp4 与逐帧 PNG，保留 7 天",
			CommonFailures: []Failure{
				{Code: "oom", Message: "4K 单帧显存不足", Action: "把 batch size 调到 1，或改用 40 GB 显存"},
			},
		},
		{
			ID: "blender_render", Name: "Blender 渲染", Category: "3D",
			Summary:   "按帧渲染 Blender 工程，支持分块并自动合并。",
			MinVRAMGB: 16, BaseMinutes: 42, DeployMinutes: 3.5, SmokeSeconds: 2, CheckpointMins: 5,
			DefaultGPUs:    []GPUModel{GPUL4, GPUT4, GPUA100},
			DefaultCommand: "blender -b scene.blend -a",
			SmokeCommand:   "blender -b scene.blend -f 1",
			InputFormats:   []string{"blend", "zip"},
			CheckpointHint: "按帧输出，失败后从下一帧继续",
			OutputHint:     "输出 PNG 序列与 mp4，保留 14 天",
			CommonFailures: []Failure{
				{Code: "missing_texture", Message: "工程引用了未上传的贴图", Action: "打包资源或上传 zip 工程"},
			},
		},
		{
			ID: "comfyui_workflow", Name: "ComfyUI 工作流", Category: "生成",
			Summary:   "运行 ComfyUI 工作流 JSON，批量生成图片或视频。",
			MinVRAMGB: 24, BaseMinutes: 20, DeployMinutes: 4, SmokeSeconds: 2, CheckpointMins: 5,
			DefaultGPUs:    []GPUModel{GPUL4, GPUA100, GPUT4},
			DefaultCommand: "python run_comfy.py --workflow workflow.json",
			SmokeCommand:   "python run_comfy.py --workflow workflow.json --limit 1",
			InputFormats:   []string{"workflow.json", "png", "zip"},
			CheckpointHint: "按任务批次记录完成项，可跳过已完成",
			OutputHint:     "输出 png/mp4 与 manifest，保留 7 天",
		},
		{
			ID: "whisper_batch", Name: "Whisper 批量转写", Category: "音频",
			Summary:   "批量转写音频或视频，输出字幕与结构化文本。",
			MinVRAMGB: 16, BaseMinutes: 30, DeployMinutes: 1.5, SmokeSeconds: 2, CheckpointMins: 5,
			DefaultGPUs:    []GPUModel{GPUT4, GPUL4},
			DefaultCommand: "python transcribe.py --input /data --format srt",
			SmokeCommand:   "python transcribe.py --input /data --limit 1",
			InputFormats:   []string{"mp3", "wav", "mp4"},
			CheckpointHint: "每个文件独立输出，天然可恢复",
			OutputHint:     "输出 srt/json，保留 30 天",
		},
		{
			ID: "lora_training", Name: "LoRA / RVC 训练", Category: "训练",
			Summary:   "在小型数据集上训练 LoRA 或 RVC 音色模型。",
			MinVRAMGB: 24, BaseMinutes: 75, DeployMinutes: 3, SmokeSeconds: 3, CheckpointMins: 10,
			DefaultGPUs:    []GPUModel{GPUL4, GPUA100},
			DefaultCommand: "python train_lora.py --config train.yaml",
			SmokeCommand:   "python train_lora.py --config train.yaml --steps 10",
			InputFormats:   []string{"zip"},
			CheckpointHint: "每 10 分钟保存权重，恢复时读取最新 checkpoint",
			OutputHint:     "输出 safetensors 与训练日志，保留 30 天",
		},
		{
			ID: "video_generation", Name: "视频生成", Category: "生成",
			Summary:   "文本或图片生成短视频，需要较大显存与模型下载。",
			MinVRAMGB: 40, BaseMinutes: 15, DeployMinutes: 6, SmokeSeconds: 3, CheckpointMins: 5,
			DefaultGPUs:    []GPUModel{GPUA100, GPUH100, GPUG4},
			DefaultCommand: "python generate_video.py --prompt prompt.txt",
			SmokeCommand:   "python generate_video.py --prompt prompt.txt --frames 8",
			InputFormats:   []string{"txt", "png"},
			CheckpointHint: "按片段保存，支持拼接续跑",
			OutputHint:     "输出 mp4，保留 3 天",
		},
		{
			ID: "custom_notebook", Name: "自定义 Notebook", Category: "自定义",
			Summary:   "上传 .ipynb，按顺序执行全部单元格。",
			MinVRAMGB: 16, BaseMinutes: 30, DeployMinutes: 1, SmokeSeconds: 2, CheckpointMins: 10,
			DefaultGPUs:    []GPUModel{GPUT4, GPUL4, GPUA100},
			DefaultCommand: "jupyter nbconvert --to notebook --execute run.ipynb",
			SmokeCommand:   "python -c \"import torch; print(torch.cuda.get_device_name(0))\"",
			InputFormats:   []string{"ipynb", "zip"},
			CheckpointHint: "在长循环中手动保存中间结果",
			OutputHint:     "输出执行后的 ipynb 与工作目录，保留 7 天",
		},
		{
			ID: "custom_script", Name: "自定义脚本", Category: "自定义",
			Summary:   "运行任意入口脚本，平台负责环境、日志和回收。",
			MinVRAMGB: 8, BaseMinutes: 25, DeployMinutes: 1, SmokeSeconds: 2, CheckpointMins: 10,
			DefaultGPUs:    []GPUModel{GPUT4, GPUL4},
			DefaultCommand: "python main.py",
			SmokeCommand:   "python -c \"print('smoke ok')\"",
			InputFormats:   []string{"py", "zip", "git"},
			CheckpointHint: "脚本需自行写入 checkpoint 目录",
			OutputHint:     "输出 output/ 目录，保留 7 天",
		},
		{
			ID: "git_repo", Name: "Git 仓库", Category: "自定义",
			Summary:   "克隆仓库、安装依赖并执行约定的入口命令。",
			MinVRAMGB: 16, BaseMinutes: 35, DeployMinutes: 2, SmokeSeconds: 2, CheckpointMins: 10,
			DefaultGPUs:    []GPUModel{GPUT4, GPUL4, GPUA100},
			DefaultCommand: "bash scripts/run.sh",
			SmokeCommand:   "bash scripts/smoke.sh",
			InputFormats:   []string{"git url", "requirements.txt"},
			CheckpointHint: "依赖与输出都需落在工作区",
			OutputHint:     "输出 output/ 与 environment.txt，保留 7 天",
		},
	}
}

// NormalizeGPUs upper-cases and trims models, returning an error for anything
// that is not in the catalog.
func (c *Catalog) NormalizeGPUs(models []GPUModel) ([]GPUModel, error) {
	if len(models) == 0 {
		return nil, fmt.Errorf("至少选择一个 GPU 型号")
	}
	out := make([]GPUModel, 0, len(models))
	seen := make(map[GPUModel]bool, len(models))
	for _, raw := range models {
		model := GPUModel(strings.ToUpper(strings.TrimSpace(string(raw))))
		if _, ok := c.gpus[model]; !ok {
			return nil, fmt.Errorf("未知 GPU 型号 %q", raw)
		}
		if seen[model] {
			return nil, fmt.Errorf("GPU 型号 %q 重复", model)
		}
		seen[model] = true
		out = append(out, model)
	}
	return out, nil
}
