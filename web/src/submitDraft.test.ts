import { describe, expect, it } from "vitest";
import type { Template } from "./api";
import {
  applyTemplate,
  buildPayload,
  clampRuntime,
  draftReducer,
  emptyDraft,
  toggleGpu,
} from "./submitDraft";

const template: Template = {
  id: "video_super_resolution",
  name: "Video super-resolution",
  category: "Video",
  summary: "Upscale.",
  minVramGb: 24,
  baseMinutes: 58,
  deployMinutes: 2.2,
  defaultGpus: ["L4", "A100", "T4"],
  smokeSeconds: 2,
  checkpointMinutes: 10,
  defaultCommand: "python run.py",
  smokeCommand: "python run.py --frames 2",
  inputFormats: ["mp4"],
  checkpointHint: "Every 10 minutes",
  outputHint: "mp4",
  commonFailures: [],
};

describe("submit draft", () => {
  it("applies template defaults without discarding a custom name", () => {
    const named = { ...emptyDraft, name: "Reel 04" };
    const next = applyTemplate(named, template);
    expect(next.name).toBe("Reel 04");
    expect(next.gpus).toEqual(["L4", "A100", "T4"]);
    expect(next.minVram).toBe(24);
    expect(next.command).toBe("python run.py");
    expect(next.maxRuntime).toBe(116);
  });

  it("resets the name when the draft is unnamed", () => {
    const next = applyTemplate(emptyDraft, template);
    expect(next.name).toBe("Video super-resolution");
  });

  it("keeps GPU selection order", () => {
    let draft = toggleGpu(emptyDraft, "L4");
    draft = toggleGpu(draft, "T4");
    draft = toggleGpu(draft, "A100");
    expect(draft.gpus).toEqual(["L4", "T4", "A100"]);
    draft = toggleGpu(draft, "T4");
    expect(draft.gpus).toEqual(["L4", "A100"]);
  });

  it("clamps runtime to the tier limit", () => {
    expect(clampRuntime("interactive", 90)).toBe(30);
    expect(clampRuntime("batch", 3000)).toBe(720);
    const next = draftReducer({ ...emptyDraft, maxRuntime: 180 }, { type: "qos", qos: "interactive" });
    expect(next.maxRuntime).toBe(30);
  });

  it("builds the nested API payload", () => {
    const draft = applyTemplate(
      { ...emptyDraft, name: "Reel", inputsText: "a.mp4\n\n b.zip " },
      template,
    );
    const payload = buildPayload(draft, "proj_1", template);
    expect(payload.projectId).toBe("proj_1");
    expect(payload.templateId).toBe("video_super_resolution");
    expect(payload.inputArtifacts).toHaveLength(2);
    expect(payload.inputArtifacts[1].name).toBe("b.zip");
    expect(payload.resource.gpuPreference).toEqual(["L4", "A100", "T4"]);
    expect(payload.execution.checkpointIntervalMinutes).toBe(10);
    expect(payload.budget.autoStopAtLimit).toBe(true);
    expect(payload.scheduling.qos).toBe("standard");
  });
});
