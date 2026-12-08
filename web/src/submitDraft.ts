import type { SubmitPayload, Template } from "./api";

export interface Draft {
  templateId: string;
  name: string;
  command: string;
  smoke: string;
  output: string;
  inputsText: string;
  gpus: string[];
  minVram: number;
  fallback: boolean;
  preemption: boolean;
  migration: boolean;
  maxRuntime: number;
  deadline: string;
  qos: string;
  budget: number;
  warning: number;
  maxWait: number;
}

export const QOS_LIMITS: Record<string, number> = {
  interactive: 30,
  standard: 180,
  batch: 720,
  opportunistic: 240,
  reserved: 480,
  urgent: 120,
};

export const emptyDraft: Draft = {
  templateId: "",
  name: "",
  command: "",
  smoke: "",
  output: "/output",
  inputsText: "",
  gpus: [],
  minVram: 16,
  fallback: true,
  preemption: false,
  migration: false,
  maxRuntime: 60,
  deadline: "",
  qos: "standard",
  budget: 6,
  warning: 0.8,
  maxWait: 60,
};

export function applyTemplate(draft: Draft, template: Template): Draft {
  return {
    ...draft,
    templateId: template.id,
    name: draft.name || template.name,
    command: template.defaultCommand,
    smoke: template.smokeCommand,
    output: "/output",
    gpus: [...template.defaultGpus],
    minVram: template.minVramGb,
    maxRuntime: clampRuntime(draft.qos, Math.max(10, Math.ceil(template.baseMinutes * 2))),
  };
}

export function clampRuntime(qos: string, minutes: number): number {
  const limit = QOS_LIMITS[qos] ?? 180;
  return Math.max(1, Math.min(Math.round(minutes) || 1, limit));
}

export function toggleGpu(draft: Draft, gpu: string): Draft {
  const index = draft.gpus.indexOf(gpu);
  if (index >= 0) {
    return { ...draft, gpus: draft.gpus.filter((model) => model !== gpu) };
  }
  return { ...draft, gpus: [...draft.gpus, gpu] };
}

export function validateDraft(draft: Draft): string[] {
  const problems: string[] = [];
  if (!draft.templateId) problems.push("template");
  if (draft.gpus.length === 0) problems.push("gpus");
  if (draft.budget <= 0) problems.push("budget");
  if (draft.maxRuntime <= 0) problems.push("runtime");
  if (draft.warning <= 0 || draft.warning >= 1) problems.push("warning");
  return problems;
}

export function buildPayload(
  draft: Draft,
  projectId: string,
  template: Template | undefined,
  submittedBy = "u_lin",
): SubmitPayload {
  const inputs = draft.inputsText
    .split("\n")
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line, index) => ({ artifactId: `art_input_${index + 1}`, name: line }));
  return {
    projectId,
    templateId: draft.templateId,
    displayName: draft.name || template?.name || draft.templateId,
    submittedBy,
    inputArtifacts: inputs,
    resource: {
      gpuPreference: draft.gpus,
      minVramGb: draft.minVram,
      allowFallback: draft.fallback,
      allowMigration: draft.migration,
      allowPreemption: draft.preemption,
      maxWaitMinutes: draft.maxWait,
    },
    execution: {
      command: draft.command,
      smokeTestSeconds: template?.smokeSeconds ?? 2,
      maxRuntimeMinutes: draft.maxRuntime,
      checkpointIntervalMinutes: template?.checkpointMinutes ?? 5,
      outputDirectory: draft.output,
    },
    budget: {
      maxCredits: draft.budget,
      warningThreshold: draft.warning,
      autoStopAtLimit: true,
    },
    scheduling: {
      qos: draft.qos as SubmitPayload["scheduling"]["qos"],
      deadline: draft.deadline ? new Date(draft.deadline).toISOString() : undefined,
    },
  };
}

export type DraftAction =
  | { type: "template"; template: Template }
  | { type: "field"; field: keyof Draft; value: Draft[keyof Draft] }
  | { type: "gpu"; gpu: string }
  | { type: "qos"; qos: string }
  | { type: "reset"; draft?: Draft };

export function draftReducer(draft: Draft, action: DraftAction): Draft {
  switch (action.type) {
    case "template":
      return applyTemplate(draft, action.template);
    case "field":
      return { ...draft, [action.field]: action.value } as Draft;
    case "gpu":
      return toggleGpu(draft, action.gpu);
    case "qos":
      return {
        ...draft,
        qos: action.qos,
        maxRuntime: clampRuntime(action.qos, draft.maxRuntime),
      };
    case "reset":
      return action.draft ?? emptyDraft;
  }
}
