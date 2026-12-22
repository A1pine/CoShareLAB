// Package i18n provides Chinese/English text for everything the control plane
// says to a human. Domain content uses Text values, while lifecycle copy uses
// stable keys so the API and console can switch locale without state changes.
package i18n

import (
	"strings"
)

// Locale is a supported UI language.
type Locale string

const (
	ZH Locale = "zh"
	EN Locale = "en"
)

// Parse normalizes Accept-Language tags such as "en-US" or "zh-CN".
func Parse(raw string) Locale {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(value, "en"):
		return EN
	case strings.HasPrefix(value, "zh"):
		return ZH
	default:
		return ZH
	}
}

// Valid reports whether the locale is supported.
func (l Locale) Valid() bool { return l == ZH || l == EN }

// Text is bilingual content embedded in domain data. It serializes as an
// object so the console can switch language without a refetch.
type Text struct {
	ZH string `json:"zh"`
	EN string `json:"en"`
}

// NewText builds a bilingual value.
func NewText(zh, en string) Text { return Text{ZH: zh, EN: en} }

// For returns the requested language, falling back to the other one.
func (t Text) For(locale Locale) string {
	if locale == EN {
		if t.EN != "" {
			return t.EN
		}
		return t.ZH
	}
	if t.ZH != "" {
		return t.ZH
	}
	return t.EN
}

// Bundle holds keyed lifecycle copy. Keys are stable API identifiers.
type Bundle struct {
	entries map[string]Text
}

// Default returns the platform copy catalog.
func Default() *Bundle {
	b := &Bundle{entries: make(map[string]Text, 256)}
	add := func(key, zh, en string) { b.entries[key] = Text{ZH: zh, EN: en} }
	addPair := func(key string, text Text) { b.entries[key] = text }

	content := map[string]Text{
		"template.video_super_resolution.name":                NewText("视频超分与补帧", "Video super-resolution"),
		"template.video_super_resolution.summary":             NewText("把 720p 素材提升到 4K，并可选择补帧到 60fps。", "Upscale 720p footage to 4K with optional 60fps interpolation."),
		"template.video_super_resolution.category":            NewText("视频", "Video"),
		"template.video_super_resolution.checkpoint":          NewText("每 10 分钟写入一次分片结果，支持断点续跑", "Writes shard results every 10 minutes; resumes from the last shard"),
		"template.video_super_resolution.output":              NewText("输出 mp4 与逐帧 PNG，保留 7 天", "MP4 and PNG frames, retained for 7 days"),
		"template.video_super_resolution.input.0":             NewText("jpg/png 帧序列", "JPG/PNG frame sequence"),
		"template.video_super_resolution.input.1":             NewText("mp4", "MP4"),
		"template.video_super_resolution.input.2":             NewText("zip", "ZIP"),
		"template.video_super_resolution.failure.oom.message": NewText("4K 单帧显存不足", "A single 4K frame runs out of VRAM"),
		"template.video_super_resolution.failure.oom.action":  NewText("把 batch size 调到 1，或改用 40 GB 显存", "Set batch size to 1, or use a 40 GB GPU"),

		"template.blender_render.name":                            NewText("Blender 渲染", "Blender rendering"),
		"template.blender_render.summary":                         NewText("按帧渲染 Blender 工程，支持分块并自动合并。", "Render a Blender project frame by frame, with chunked output and automatic merge."),
		"template.blender_render.category":                        NewText("3D", "3D"),
		"template.blender_render.checkpoint":                      NewText("按帧输出，失败后从下一帧继续", "Frame outputs resume from the next unfinished frame"),
		"template.blender_render.output":                          NewText("输出 PNG 序列与 mp4，保留 14 天", "PNG sequence and MP4, retained for 14 days"),
		"template.blender_render.input.0":                         NewText("blend", "Blend"),
		"template.blender_render.input.1":                         NewText("zip", "ZIP"),
		"template.blender_render.failure.missing_texture.message": NewText("工程引用了未上传的贴图", "The project references missing textures"),
		"template.blender_render.failure.missing_texture.action":  NewText("打包资源或上传 zip 工程", "Pack the assets or upload a ZIP project"),

		"template.comfyui_workflow.name":       NewText("ComfyUI 工作流", "ComfyUI workflow"),
		"template.comfyui_workflow.summary":    NewText("运行 ComfyUI 工作流 JSON，批量生成图片或视频。", "Run a ComfyUI workflow JSON to batch-generate images or video."),
		"template.comfyui_workflow.category":   NewText("生成", "Generation"),
		"template.comfyui_workflow.checkpoint": NewText("按任务批次记录完成项，可跳过已完成", "Records finished batches so completed items are skipped"),
		"template.comfyui_workflow.output":     NewText("输出 png/mp4 与 manifest，保留 7 天", "PNG/MP4 outputs and a manifest, retained for 7 days"),
		"template.comfyui_workflow.input.0":    NewText("workflow.json", "workflow.json"),
		"template.comfyui_workflow.input.1":    NewText("png", "PNG"),
		"template.comfyui_workflow.input.2":    NewText("zip", "ZIP"),

		"template.whisper_batch.name":       NewText("Whisper 批量转写", "Whisper batch transcription"),
		"template.whisper_batch.summary":    NewText("批量转写音频或视频，输出字幕与结构化文本。", "Transcribe audio or video in batches into subtitles and structured text."),
		"template.whisper_batch.category":   NewText("音频", "Audio"),
		"template.whisper_batch.checkpoint": NewText("每个文件独立输出，天然可恢复", "Each file is an independent output, so the job is naturally resumable"),
		"template.whisper_batch.output":     NewText("输出 srt/json，保留 30 天", "SRT/JSON outputs, retained for 30 days"),
		"template.whisper_batch.input.0":    NewText("mp3", "MP3"),
		"template.whisper_batch.input.1":    NewText("wav", "WAV"),
		"template.whisper_batch.input.2":    NewText("mp4", "MP4"),

		"template.lora_training.name":       NewText("LoRA / RVC 训练", "LoRA & RVC training"),
		"template.lora_training.summary":    NewText("在小型数据集上训练 LoRA 或 RVC 音色模型。", "Train LoRA adapters or RVC voice models on small datasets."),
		"template.lora_training.category":   NewText("训练", "Training"),
		"template.lora_training.checkpoint": NewText("每 10 分钟保存权重，恢复时读取最新 checkpoint", "Saves weights every 10 minutes and resumes from the latest checkpoint"),
		"template.lora_training.output":     NewText("输出 safetensors 与训练日志，保留 30 天", "Safetensors and training logs, retained for 30 days"),
		"template.lora_training.input.0":    NewText("zip", "ZIP"),

		"template.video_generation.name":       NewText("视频生成", "Video generation"),
		"template.video_generation.summary":    NewText("文本或图片生成短视频，需要较大显存与模型下载。", "Generate short videos from text or images; needs large VRAM and model downloads."),
		"template.video_generation.category":   NewText("生成", "Generation"),
		"template.video_generation.checkpoint": NewText("按片段保存，支持拼接续跑", "Saves per segment and resumes by concatenation"),
		"template.video_generation.output":     NewText("输出 mp4，保留 3 天", "MP4 output, retained for 3 days"),
		"template.video_generation.input.0":    NewText("txt", "TXT"),
		"template.video_generation.input.1":    NewText("png", "PNG"),

		"template.custom_notebook.name":       NewText("自定义 Notebook", "Custom notebook"),
		"template.custom_notebook.summary":    NewText("上传 .ipynb，按顺序执行全部单元格。", "Upload an .ipynb and execute every cell in order."),
		"template.custom_notebook.category":   NewText("自定义", "Custom"),
		"template.custom_notebook.checkpoint": NewText("在长循环中手动保存中间结果", "Save intermediate results manually inside long loops"),
		"template.custom_notebook.output":     NewText("输出执行后的 ipynb 与工作目录，保留 7 天", "Executed notebook and working directory, retained for 7 days"),
		"template.custom_notebook.input.0":    NewText("ipynb", "IPYNB"),
		"template.custom_notebook.input.1":    NewText("zip", "ZIP"),

		"template.custom_script.name":       NewText("自定义脚本", "Custom script"),
		"template.custom_script.summary":    NewText("运行任意入口脚本，平台负责环境、日志和回收。", "Run any entry script; the platform handles the environment, logs and teardown."),
		"template.custom_script.category":   NewText("自定义", "Custom"),
		"template.custom_script.checkpoint": NewText("脚本需自行写入 checkpoint 目录", "The script must write to the checkpoint directory"),
		"template.custom_script.output":     NewText("输出 output/ 目录，保留 7 天", "output/ directory, retained for 7 days"),
		"template.custom_script.input.0":    NewText("py", "PY"),
		"template.custom_script.input.1":    NewText("zip", "ZIP"),
		"template.custom_script.input.2":    NewText("git", "Git"),

		"template.git_repo.name":       NewText("Git 仓库", "Git repository"),
		"template.git_repo.summary":    NewText("克隆仓库、安装依赖并执行约定的入口命令。", "Clone the repository, install dependencies and run the agreed entry command."),
		"template.git_repo.category":   NewText("自定义", "Custom"),
		"template.git_repo.checkpoint": NewText("依赖与输出都需落在工作区", "Dependencies and outputs must live in the workspace"),
		"template.git_repo.output":     NewText("输出 output/ 与 environment.txt，保留 7 天", "output/ and environment.txt, retained for 7 days"),
		"template.git_repo.input.0":    NewText("git url", "Git URL"),
		"template.git_repo.input.1":    NewText("requirements.txt", "requirements.txt"),

		"gpu.T4.positioning":   NewText("易获得的保底卡", "Easy-to-get fallback"),
		"gpu.L4.positioning":   NewText("主力卡", "Workhorse"),
		"gpu.A100.positioning": NewText("高速卡", "High-speed"),
		"gpu.G4.positioning":   NewText("大显存卡", "Large VRAM"),
		"gpu.H100.positioning": NewText("高门槛卡", "High-end"),
		"gpu.T4.scenario.0":    NewText("Whisper 转写", "Whisper transcription"),
		"gpu.T4.scenario.1":    NewText("轻量超分", "Light upscaling"),
		"gpu.T4.scenario.2":    NewText("批处理", "Batch jobs"),
		"gpu.L4.scenario.0":    NewText("视频模型", "Video models"),
		"gpu.L4.scenario.1":    NewText("ComfyUI", "ComfyUI"),
		"gpu.L4.scenario.2":    NewText("Blender", "Blender"),
		"gpu.A100.scenario.0":  NewText("长视频", "Long video"),
		"gpu.A100.scenario.1":  NewText("训练", "Training"),
		"gpu.A100.scenario.2":  NewText("复杂二创", "Complex remix"),
		"gpu.G4.scenario.0":    NewText("大模型", "Large models"),
		"gpu.G4.scenario.1":    NewText("超大工作流", "Very large workflows"),
		"gpu.H100.scenario.0":  NewText("特定高端任务", "Specialized high-end jobs"),

		"qos.interactive.label":         NewText("交互", "Interactive"),
		"qos.interactive.description":   NewText("短任务、调试与试跑，最快响应", "Short jobs, debugging and smoke runs with the fastest response"),
		"qos.standard.label":            NewText("标准", "Standard"),
		"qos.standard.description":      NewText("默认档位，公平排队", "Default tier with fair queueing"),
		"qos.batch.label":               NewText("批处理", "Batch"),
		"qos.batch.description":         NewText("长任务，适合夜间运行", "Long jobs, ideal overnight"),
		"qos.opportunistic.label":       NewText("机会式", "Opportunistic"),
		"qos.opportunistic.description": NewText("积分折扣，可被抢占", "Discounted credits, preemptible"),
		"qos.reserved.label":            NewText("预约", "Reserved"),
		"qos.reserved.description":      NewText("提前预约资源窗口", "Pre-booked resource window"),
		"qos.urgent.label":              NewText("加急", "Urgent"),
		"qos.urgent.description":        NewText("需要项目管理员授权", "Requires project-admin approval"),

		"assumption.runtime_capped":  NewText("运行时间按最长 %d 分钟截断，实际可能未完成", "Runtime capped at %d minutes; the job may not finish"),
		"assumption.vram_short":      NewText("%s 显存 %d GB 不满足最低 %d GB", "%s has %d GB VRAM, below the required %d GB"),
		"assumption.deploy_download": NewText("首次部署需要下载模型；保持工作区可复用后续部署", "The first deployment downloads models; keeping the workspace lets later jobs reuse them"),
		"warning.budget_low":         NewText("预算上限 {budget} 低于最低预计消耗 {cheapest}，任务可能在完成前停止", "The budget cap {budget} is below the cheapest estimate {cheapest}; the job may stop before finishing"),
		"warning.runtime_short":      NewText("最长运行时间小于预计运行时间，任务可能被截断", "The maximum runtime is shorter than the estimate; the job may be truncated"),
	}
	for key, text := range content {
		addPair(key, text)
	}

	for _, entry := range []struct {
		state, zh, en string
	}{
		{"DRAFT", "草稿", "Draft"},
		{"VALIDATING", "预检中", "Validating"},
		{"WAITING_BUDGET", "等待预算", "Waiting for budget"},
		{"QUEUED", "排队中", "Queued"},
		{"CLAIMING", "抢卡中", "Claiming GPU"},
		{"OFFERED", "已锁定", "GPU reserved"},
		{"STARTING", "启动中", "Starting"},
		{"SMOKE_TEST", "试跑中", "Smoke test"},
		{"RUNNING", "全量运行", "Running"},
		{"CHECKPOINTING", "保存中", "Checkpointing"},
		{"FINALIZING", "收尾中", "Finalizing"},
		{"SUCCEEDED", "已完成", "Succeeded"},
		{"RETRYING", "重试中", "Retrying"},
		{"REQUEUED", "已重新排队", "Requeued"},
		{"PREEMPTED", "已让出 GPU", "Preempted"},
		{"EXPIRED", "已超时", "Expired"},
		{"FAILED", "需要处理", "Needs attention"},
		{"CANCELLED", "已停止", "Cancelled"},
	} {
		add("state."+entry.state, entry.zh, entry.en)
	}

	for _, entry := range []struct {
		code, zh, en string
	}{
		{"submitted", "任务已提交，正在预检", "Submitted, validating the request"},
		{"validated", "预检通过", "Validation passed"},
		{"validation_failed", "任务参数未通过预检", "The request failed validation"},
		{"budget_held", "已预留积分，进入队列", "Budget reserved, joined the queue"},
		{"insufficient_credits", "可用积分不足，任务尚未进入抢卡", "Not enough available credits to start claiming"},
		{"queued", "已进入队列", "Queued"},
		{"claim_started", "正在按候选顺序申请 GPU", "Claiming GPUs in preference order"},
		{"claim_succeeded", "已为你锁定 GPU，45 秒内确认", "GPU reserved; confirming within 45 seconds"},
		{"inventory_unavailable", "候选 GPU 当前没有空闲库存", "No candidate GPU has free capacity right now"},
		{"account_conflict_412", "同账号已占用该型号 GPU（412）", "This account already holds the same GPU model (412)"},
		{"gpu_ineligible", "当前账号没有该 GPU 的资格，或显存不满足需求", "No account is eligible for this GPU, or VRAM is insufficient"},
		{"quota_exhausted", "账号配额已用完", "The account quota is exhausted"},
		{"provider_balance_exhausted", "账号外部额度不足，已退回预留积分", "The external account balance is exhausted; the hold was released"},
		{"provider_timeout", "控制连接超时，远端任务可能仍在运行", "The control connection timed out; the remote job may still be running"},
		{"lease_expired", "45 秒内未确认启动，已释放该 GPU", "The GPU was not confirmed within 45 seconds and has been released"},
		{"session_ready", "运行环境已就绪", "The runtime is ready"},
		{"started", "GPU 已分配，正在准备运行环境", "GPU assigned; preparing the runtime"},
		{"smoke_test_started", "开始运行短样本", "Smoke test started"},
		{"checkpoint_done", "已从 Checkpoint 继续", "Resumed from the checkpoint"},
		{"finalizing", "正在保存结果和 Checkpoint", "Saving results and checkpoints"},
		{"smoke_test_passed", "试跑成功，正在执行完整任务", "Smoke test passed; running the full job"},
		{"smoke_test_failed", "试跑失败，需要修改参数或输入", "Smoke test failed; adjust parameters or inputs"},
		{"checkpointed", "已写入并上传 Checkpoint", "Checkpoint written and uploaded"},
		{"finalized", "结果已保存", "Results saved"},
		{"preempted", "已保存 Checkpoint 并让出 GPU", "Checkpoint saved; GPU released"},
		{"machine_reclaimed", "机器被平台回收，可从最近 Checkpoint 继续", "The machine was reclaimed; the job can resume from its checkpoint"},
		{"max_runtime_exceeded", "已达到最长运行时间", "The maximum runtime was reached"},
		{"budget_warning", "积分使用已达到提醒阈值", "Credit usage reached the warning threshold"},
		{"budget_hard_stop", "已达到积分硬上限，任务已停止", "The hard credit limit was reached; the job was stopped"},
		{"retry_requested", "任务已重新排队", "The job was requeued"},
		{"cancelled", "已停止运行并释放剩余积分", "Stopped and released the remaining hold"},
		{"gpu_policy_expanded", "GPU 候选范围已扩大", "The GPU candidate set was expanded"},
		{"fallback_enabled", "已启用 T4 保底", "T4 fallback enabled"},
		{"migration_enabled", "已允许双卡接力迁移", "Dual-GPU migration enabled"},
		{"max_wait_exceeded", "已达到最长等待时间", "The maximum wait time was reached"},
		{"high_priority_ahead", "前方有更高优先级的任务", "Higher-priority jobs are ahead"},
		{"ready", "资源满足，即将申请 GPU", "Resources are available; claiming next"},
		{"concurrency_limit", "项目并发已满", "The project concurrency limit is reached"},
		{"fencing_mismatch", "会话所有权校验失败，已放弃本次操作", "Session fencing check failed; the operation was abandoned"},
		{"orphan_reaped", "发现无人认领的会话，已回收", "An orphaned session was found and released"},
	} {
		add("reason."+entry.code+".message", entry.zh, entry.en)
	}

	for _, entry := range []struct {
		code, zh, en string
	}{
		{"insufficient_credits", "充值，或降低预算上限后重试", "Top up, or lower the budget and retry"},
		{"inventory_unavailable", "继续等待，或扩大候选范围 / 启用 T4 保底", "Wait, expand candidates, or enable T4 fallback"},
		{"account_conflict_412", "通常会在下次重试自动恢复", "Usually resolves on the next retry"},
		{"gpu_ineligible", "改用有资格的型号，或联系管理员检查账号权益", "Use an eligible model, or ask an admin to check account access"},
		{"quota_exhausted", "明天再试，或改用团队托管额度", "Retry tomorrow, or use the team-managed pool"},
		{"provider_balance_exhausted", "连接其他账号或等待额度重置", "Connect another account or wait for the quota to reset"},
		{"provider_timeout", "平台会先查询任务状态，不会立即重开", "The platform will probe the session before retrying"},
		{"lease_expired", "任务已回到队列，等待下一次申请", "The job is back in the queue for the next claim"},
		{"smoke_test_failed", "按提示修改命令、输入或批大小", "Fix the command, inputs, or batch size"},
		{"machine_reclaimed", "点击重试，平台会从断点恢复", "Retry to resume from the checkpoint"},
		{"max_runtime_exceeded", "延长最长运行时间或改用可中断的任务", "Extend the runtime or make the job checkpointable"},
		{"budget_warning", "可在账本页查看实时消费", "Watch live spend in the ledger"},
		{"budget_hard_stop", "提高预算上限后重试", "Raise the budget cap and retry"},
		{"retry_requested", "等待下一次调度", "Wait for the next scheduling cycle"},
		{"cancelled", "可重试或新建任务", "Retry or create a new job"},
		{"gpu_policy_expanded", "继续等待，通常会更早获得 GPU", "Wait; a GPU should arrive sooner"},
		{"max_wait_exceeded", "延长时间、扩大候选范围，或改为低峰时段", "Extend the wait, expand candidates, or use off-peak hours"},
		{"high_priority_ahead", "继续等待，或提高服务档位", "Wait, or raise the service tier"},
		{"ready", "无需操作", "No action needed"},
		{"concurrency_limit", "等待现有任务完成，或提高项目并发上限", "Wait for a running job, or raise the project concurrency limit"},
		{"fencing_mismatch", "刷新任务状态后重试", "Refresh the job state and retry"},
		{"insufficient_budget", "充值或降低预算上限", "Top up or lower the budget"},
	} {
		add("reason."+entry.code+".action", entry.zh, entry.en)
	}

	for _, entry := range []struct {
		code, zh, en string
	}{
		{"project_required", "必须选择项目", "A project is required"},
		{"template_unknown", "未知任务模板", "Unknown job template"},
		{"qos_unknown", "未知服务档位", "Unknown service tier"},
		{"gpu_invalid", "GPU 型号无效", "Invalid GPU model"},
		{"runtime_limit", "{tier} 档位最长运行 {minutes} 分钟", "The {tier} tier allows at most {minutes} minutes"},
		{"checkpoint_invalid", "Checkpoint 间隔不能为负", "The checkpoint interval cannot be negative"},
		{"budget_required", "必须设置积分预算上限", "A credit budget cap is required"},
		{"warning_invalid", "预算提醒阈值必须在 0 和 1 之间", "The warning threshold must be between 0 and 1"},
		{"deadline_past", "截止时间早于当前时间", "The deadline is in the past"},
		{"daily_limit_reached", "项目今日积分额度已用完", "The project daily credit limit is exhausted"},
		{"no_candidate", "没有 GPU 满足项目的白名单与显存要求", "No GPU satisfies the project allow-list and VRAM requirement"},
		{"vram_unsatisfied", "所有候选 GPU 都无法满足最低显存要求", "No candidate GPU meets the minimum VRAM"},
		{"action_unknown", "未知操作", "Unknown action"},
		{"already_finished", "任务已结束", "The job has already finished"},
		{"cancel_not_allowed", "当前状态不能取消", "The job cannot be cancelled in its current state"},
		{"already_queued", "任务已在队列中", "The job is already queued"},
		{"retry_not_allowed", "当前状态不能重试", "The job cannot be retried in its current state"},
		{"checkpoint_not_allowed", "只有运行中的任务可以手动保存", "Only a running job can checkpoint manually"},
		{"session_missing", "当前没有可用的远端会话", "No live remote session"},
		{"checkpoint_failed", "Checkpoint 失败", "Checkpoint failed"},
		{"preempt_not_allowed", "只有运行中的任务可以让出 GPU", "Only a running job can yield its GPU"},
		{"not_preemptible", "任务未声明可被抢占", "The job is not preemptible"},
		{"invalid_json", "请求体不是合法 JSON", "The request body is not valid JSON"},
		{"not_found", "资源不存在", "Resource not found"},
		{"internal", "服务器内部错误", "Internal server error"},
		{"unauthorized", "请先登录", "Please sign in first"},
		{"forbidden", "没有访问该资源的权限", "You do not have access to this resource"},
		{"invalid_credentials", "用户名或密码错误", "Incorrect username or password"},
		{"username_taken", "用户名已被占用", "That username is already taken"},
		{"last_admin", "不能停用或删除最后一个管理员", "The last active admin cannot be disabled or removed"},
		{"cannot_disable_self", "不能停用当前登录的管理员账号", "You cannot disable the account you are signed in with"},
		{"cannot_delete_self", "不能删除当前登录的管理员账号", "You cannot delete the account you are signed in with"},
		{"registration_closed", "平台暂未开放自助注册", "Self-registration is currently closed"},
		{"invite_invalid", "邀请码无效或已被撤销", "The invite code is invalid or revoked"},
		{"invite_expired", "邀请码已过期", "The invite code has expired"},
		{"invite_exhausted", "邀请码的使用次数已用完", "The invite code has no uses left"},
		{"weak_password", "密码至少需要 8 个字符", "The password must be at least 8 characters"},
		{"credential_mismatch", "当前密码不正确", "The current password is incorrect"},
		{"credential_unchanged", "新密码不能与当前密码相同", "The new password must differ from the current one"},
		{"invalid_username", "用户名需为 3–32 位小写字母、数字、点、横线或下划线", "Usernames use 3-32 characters of a-z, 0-9, dot, dash or underscore"},
		{"project_name_invalid", "项目名称需为 1–64 个字符", "Project names must be 1-64 characters"},
		{"project_description_invalid", "项目描述不能超过 500 个字符", "Project descriptions are limited to 500 characters"},
		{"project_visibility_invalid", "项目可见性无效", "Invalid project visibility"},
		{"project_forbidden", "只能修改自己的项目", "You can only modify your own projects"},
		{"project_busy", "项目仍有排队或运行中的任务，无法删除", "The project still has queued or running jobs"},
		{"notebook_not_running", "Notebook 内核未运行，请先启动", "The notebook kernel is not running; start it first"},
		{"notebook_running", "Notebook 内核正在运行，不能修改 GPU、运行时长或积分上限", "The notebook kernel is running; GPU, runtime and credit limits are locked"},
		{"notebook_kernel_failed", "Notebook 内核操作失败", "The notebook kernel operation failed"},
		{"notebook_import_failed", "无法从共享目录导入该文件", "Unable to import that file from the shared folder"},
		{"shared_path_invalid", "共享目录或文件路径无效", "Invalid shared folder or file path"},
		{"gdrive_rclone_missing", "后端主机未安装 rclone", "rclone is not installed on the backend host"},
		{"gdrive_remote_missing", "rclone 中尚未配置该 Google Drive remote", "The Google Drive remote is not configured in rclone"},
		{"gdrive_invalid", "remote 名称或挂载路径无效", "Invalid remote name or mount path"},
		{"gdrive_mount_failed", "GDrive 挂载失败", "Google Drive mount failed"},
		{"project_not_private", "只有私有项目可以管理协作成员", "Only private projects support collaborators"},
		{"member_invalid", "协作者用户名无效", "Invalid collaborator username"},
		{"user_disabled", "该账号已停用", "That account is disabled"},
		{"credit_delta_invalid", "积分调整必须非零，且绝对值不超过 10000", "Credit adjustments must be non-zero and within 10000"},
		{"credit_insufficient", "可扣减积分不足；预留和已消费积分不能扣减", "Not enough available credits; reserved and spent credits cannot be clawed back"},
		{"colab_unavailable", "Colab 鉴权服务未启用", "Colab authentication is not available"},
		{"colab_not_configured", "尚未配置 Google OAuth 客户端", "Google OAuth client is not configured"},
		{"colab_callback_invalid", "回调链接无效或已过期，请重新发起授权", "The callback link is invalid or expired; start authorization again"},
		{"colab_cli_missing", "后端主机未安装 google-colab-cli", "google-colab-cli is not installed on the backend host"},
		{"colab_cli_unauthenticated", "google-colab-cli 尚未完成 Google 登录", "google-colab-cli has not completed Google sign-in"},
		{"colab_smoke_failed", "真实 GPU 冒烟测试失败", "The real-GPU smoke test failed"},
		{"colab_dev_disabled", "模拟连接已关闭", "Simulated connections are disabled"},
		{"colab_invalid_input", "请输入有效的 Google 账号邮箱", "Enter a valid Google account email"},
		{"colab_busy", "该账号仍有运行中的会话，先停止任务再断开", "The account still has live sessions; stop jobs before disconnecting"},
		{"colab_oauth_failed", "Google 授权失败或已过期，请重试", "Google authorization failed or expired; try again"},
		{"proxy_invalid", "代理地址无效，请使用 socks5://、socks5h://、http:// 或 https://", "Invalid proxy URL; use socks5://, socks5h://, http:// or https://"},
		{"proxy_not_found", "代理不存在", "Proxy not found"},
		{"proxy_unavailable", "代理池未启用", "The proxy pool is not available"},
		{"proxy_in_use", "代理仍被 Colab 账号使用，先解除绑定再删除", "The proxy is still assigned to a Colab account"},
		{"qos_approval_required", "该服务档位需要项目管理员授权", "This service tier requires project-admin approval"},
		{"expand_not_allowed", "只有尚未开始执行的排队任务可以扩展 GPU", "Only queued jobs that have not started can expand their GPU candidates"},
		{"expand_insufficient", "扩展到更贵的 GPU 需要更多可用积分", "Expanding to a costlier GPU requires more available credits"},
	} {
		add("error."+entry.code+".message", entry.zh, entry.en)
	}
	for _, entry := range []struct {
		code, zh, en string
	}{
		{"template_unknown", "从模板列表中选择一个模板", "Pick a template from the catalog"},
		{"qos_unknown", "选择 interactive / standard / batch / opportunistic", "Choose interactive, standard, batch, or opportunistic"},
		{"gpu_invalid", "选择平台支持的 GPU 型号", "Choose a supported GPU model"},
		{"runtime_limit", "缩短最长运行时间或提升服务档位", "Shorten the runtime or raise the service tier"},
		{"budget_required", "填写可接受的最高积分", "Enter the maximum credits you accept"},
		{"deadline_past", "重新选择截止时间", "Choose a future deadline"},
		{"daily_limit_reached", "明天再提交，或联系项目管理员提高额度", "Try tomorrow, or ask a project admin to raise the limit"},
		{"no_candidate", "扩大 GPU 候选范围或降低最低显存", "Expand the GPU candidates or lower the VRAM floor"},
		{"vram_unsatisfied", "选择显存更大的 GPU 或降低要求", "Choose a larger GPU or lower the requirement"},
		{"already_finished", "无需重复操作", "No action needed"},
		{"not_preemptible", "提交时启用 allowPreemption 或使用 opportunistic 档位", "Enable allowPreemption or use the opportunistic tier"},
		{"checkpoint_failed", "稍后重试，或等待下一次自动保存", "Retry later, or wait for the next automatic checkpoint"},
		{"session_missing", "刷新任务状态；若持续出现，请重试任务", "Refresh the job; retry the job if it persists"},
		{"invalid_credentials", "检查用户名和密码，或联系管理员重置密码", "Check the username and password, or ask an admin to reset it"},
		{"registration_closed", "请向管理员索取邀请码，或等待平台开放注册", "Ask an admin for an invite code, or wait for registration to open"},
		{"invite_invalid", "向管理员索取新的邀请码", "Ask an admin for a new invite code"},
		{"invite_expired", "向管理员索取新的邀请码", "Ask an admin for a new invite code"},
		{"invite_exhausted", "向管理员索取新的邀请码", "Ask an admin for a new invite code"},
		{"weak_password", "使用至少 8 位、包含字母和数字的密码", "Use at least 8 characters with letters and digits"},
		{"credential_mismatch", "重新输入当前登录密码", "Re-enter the password you signed in with"},
		{"credential_unchanged", "设置一个与当前不同的新密码", "Choose a different new password"},
		{"invalid_username", "使用小写字母开头，可包含数字、点、横线和下划线", "Start with a lowercase letter; digits, dot, dash and underscore are allowed"},
		{"project_name_invalid", "填写 1–64 个字符的项目名称", "Enter a project name of 1-64 characters"},
		{"project_description_invalid", "缩短描述到 500 字以内", "Shorten the description to 500 characters"},
		{"project_visibility_invalid", "选择公开或私有", "Choose public or private"},
		{"project_forbidden", "复制到你自己的项目，或联系项目所有者", "Fork it into your own project, or ask the owner"},
		{"project_busy", "等待任务结束或取消任务后再删除", "Wait for jobs to finish or cancel them first"},
		{"notebook_not_running", "点击启动内核后再运行单元格", "Start the kernel before running cells"},
		{"notebook_running", "停止内核后再修改 GPU、运行时长或积分上限", "Stop the kernel before changing the GPU, runtime or credit limit"},
		{"notebook_kernel_failed", "查看单元格输出后重试，或停止内核重新启动", "Inspect the cell output and retry, or restart the kernel"},
		{"notebook_import_failed", "确认该共享目录已授权给你，且文件在目录根下", "Check that the shared folder grants you access and the file is at its root"},
		{"shared_path_invalid", "使用后端主机上真实存在的目录和根目录文件名", "Use an existing directory on the backend host and a file name at its root"},
		{"gdrive_rclone_missing", "macOS 运行 brew install rclone macfuse，Linux 安装 rclone 与 fuse3", "On macOS run brew install rclone macfuse; on Linux install rclone and fuse3"},
		{"gdrive_remote_missing", "运行 rclone config 创建 Google Drive remote", "Run rclone config to create a Google Drive remote"},
		{"gdrive_invalid", "remote 名称不含空格或斜杠，挂载路径使用绝对路径或 ~/", "Use a remote name without spaces/slashes and an absolute or ~/ mount path"},
		{"gdrive_mount_failed", "查看 rclone 日志与 macFUSE 授权后重试", "Check the rclone log and macFUSE permission, then retry"},
		{"project_not_private", "将项目设为私有后再添加协作者", "Switch the project to private before adding collaborators"},
		{"member_invalid", "输入已注册用户的用户名", "Enter the username of a registered user"},
		{"user_disabled", "先启用该账号，或选择其他用户", "Enable the account first, or choose another user"},
		{"credit_delta_invalid", "输入 1–10000 之间的非零数值", "Enter a non-zero value between 1 and 10000"},
		{"credit_insufficient", "只能扣减可用积分", "Only available credits can be withdrawn"},
		{"colab_not_configured", "配置 COLAB_OAUTH_CLIENT_ID 后重启，或使用本地模拟连接", "Set COLAB_OAUTH_CLIENT_ID and restart, or use a local simulated connection"},
		{"colab_callback_invalid", "重新生成手动授权链接并完成 Google 登录", "Generate a new manual authorization link and sign in again"},
		{"colab_cli_missing", "运行：uv tool install google-colab-cli", "Run: uv tool install google-colab-cli"},
		{"colab_cli_unauthenticated", "在主机终端完成页面显示的 Google 登录命令", "Run the Google sign-in command shown in the panel on the host"},
		{"colab_smoke_failed", "查看输出并重新运行，或检查账号的 GPU 资格", "Inspect the output and retry, or check the account's GPU entitlement"},
		{"colab_oauth_failed", "重新点击连接并完成 Google 授权", "Click connect again and finish Google authorization"},
		{"proxy_invalid", "示例：socks5://user:***@host:1080", "Example: socks5://user:***@host:1080"},
		{"proxy_in_use", "在 Colab 鉴权页把账号代理改为空或切换其他代理", "Clear or change the account proxy on the Colab auth page"},
		{"colab_busy", "等待会话释放后再断开", "Wait for the session to be released"},
		{"qos_approval_required", "改用其他服务档位，或联系项目所有者", "Use another service tier or contact the project owner"},
		{"expand_not_allowed", "取消后以新的 GPU 配置重新提交，或等待任务结束", "Cancel and resubmit with the new GPU policy, or wait for the job to finish"},
		{"expand_insufficient", "降低 GPU 档位或预算，或等待其他任务释放积分", "Lower the GPU tier or budget, or wait for other jobs to release credits"},
	} {
		add("error."+entry.code+".action", entry.zh, entry.en)
	}

	for _, entry := range []struct {
		state, zh, en string
	}{
		{"DRAFT", "提交任务以进入预检", "Submit the job to validate it"},
		{"WAITING_BUDGET", "充值，或降低预算上限", "Top up or lower the budget cap"},
		{"QUEUED", "等待下一次调度", "Wait for the next scheduling cycle"},
		{"CLAIMING", "正在申请 GPU，无需操作", "Claiming a GPU; no action needed"},
		{"OFFERED", "等待运行时确认", "Waiting for runtime confirmation"},
		{"STARTING", "无需操作", "No action needed"},
		{"SMOKE_TEST", "无需操作", "No action needed"},
		{"RUNNING", "无需操作；完成后会自动上传结果", "No action needed; results upload automatically"},
		{"CHECKPOINTING", "无需操作", "No action needed"},
		{"FINALIZING", "正在保存结果", "Saving results"},
		{"SUCCEEDED", "下载产物", "Download the artifacts"},
		{"FAILED", "修改参数或输入后重试", "Fix the parameters or inputs and retry"},
		{"CANCELLED", "可重试或新建任务", "Retry or create a new job"},
		{"EXPIRED", "延长等待时间、扩大候选范围，或改到低峰时段", "Extend the wait, expand candidates, or use off-peak hours"},
		{"PREEMPTED", "等待重新调度", "Wait to be rescheduled"},
		{"REQUEUED", "等待重新调度", "Wait to be rescheduled"},
		{"RETRYING", "等待重新调度", "Wait to be rescheduled"},
		{"VALIDATING", "无需操作", "No action needed"},
	} {
		add("next."+entry.state, entry.zh, entry.en)
	}

	for _, entry := range []struct {
		event, zh, en string
	}{
		{"job.created", "任务已提交", "Job created"},
		{"job.validated", "预检通过", "Job validated"},
		{"job.queued", "已进入队列", "Job queued"},
		{"job.priority.changed", "优先级或资源策略已变更", "Priority or resource policy changed"},
		{"job.claim.started", "开始申请 GPU", "Claim started"},
		{"job.claim.failed", "本次申请未成功", "Claim attempt failed"},
		{"job.claim.succeeded", "已锁定 GPU", "GPU claimed"},
		{"session.assigned", "已分配远端会话", "Remote session assigned"},
		{"session.ready", "运行环境已就绪", "Session ready"},
		{"smoke_test.started", "开始试跑", "Smoke test started"},
		{"smoke_test.passed", "试跑通过", "Smoke test passed"},
		{"job.running", "开始全量运行", "Full run started"},
		{"job.checkpointed", "已保存 Checkpoint", "Checkpoint saved"},
		{"job.succeeded", "任务完成", "Job succeeded"},
		{"job.failed", "任务失败", "Job failed"},
		{"job.cancelled", "任务已取消", "Job cancelled"},
		{"job.preempted", "任务已让出 GPU", "Job preempted"},
		{"job.requeued", "任务已重新排队", "Job requeued"},
		{"budget.warning", "预算提醒", "Budget warning"},
		{"budget.stopped", "预算硬上限停止", "Budget hard stop"},
		{"session.lease_expired", "确认租约过期", "Confirmation lease expired"},
		{"session.orphan_reaped", "已回收孤儿会话", "Orphaned session released"},
	} {
		add("event."+entry.event, entry.zh, entry.en)
	}

	for _, entry := range []struct {
		key, zh, en string
	}{
		{"ledger.grant", "平台发放积分", "Platform credit grant"},
		{"ledger.hold.estimate", "任务预算预留", "Job budget reservation"},
		{"ledger.hold.retry", "重试预算预留", "Retry budget reservation"},
		{"ledger.hold.resume", "预算恢复预留", "Budget resumed reservation"},
		{"ledger.release.cancel", "取消任务，退回预留", "Cancelled; hold released"},
		{"ledger.release.complete", "任务完成，退回未使用预留", "Completed; unused hold released"},
		{"ledger.release.failed", "任务失败，退回预留", "Failed; hold released"},
		{"ledger.release.balance", "外部额度不足，退回预留", "External balance exhausted; hold released"},
		{"ledger.release.expired", "超过最长等待时间，退回预留", "Max wait exceeded; hold released"},
		{"ledger.capture.run", "运行结算", "Runtime settlement"},
		{"ledger.adjust.add", "管理员增加积分", "Admin credit grant"},
		{"ledger.adjust.remove", "管理员扣减积分", "Admin credit withdrawal"},
	} {
		addPair(entry.key, NewText(entry.zh, entry.en))
	}
	return b
}

// T translates a key and substitutes {name} placeholders.
func (b *Bundle) T(locale Locale, key string, params map[string]string) string {
	text, ok := b.entries[key]
	if !ok {
		return key
	}
	out := text.For(locale)
	for name, value := range params {
		out = strings.ReplaceAll(out, "{"+name+"}", value)
	}
	return out
}

// Has reports whether a key exists.
func (b *Bundle) Has(key string) bool {
	_, ok := b.entries[key]
	return ok
}

// Len returns the catalog size (used by tests and the i18n endpoint).
func (b *Bundle) Len() int { return len(b.entries) }

// Entries returns a copy of the catalog for the console's key fallback.
func (b *Bundle) Entries() map[string]Text {
	out := make(map[string]Text, len(b.entries))
	for key, text := range b.entries {
		out[key] = text
	}
	return out
}
