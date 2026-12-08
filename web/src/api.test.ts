import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, api, setApiLang, type SubmitPayload } from "./api";

const payload: SubmitPayload = {
  projectId: "proj_1",
  templateId: "custom_script",
  displayName: "Test",
  submittedBy: "u1",
  inputArtifacts: [],
  resource: {
    gpuPreference: ["L4"],
    minVramGb: 24,
    allowFallback: true,
    allowMigration: false,
    allowPreemption: false,
    maxWaitMinutes: 30,
  },
  execution: {
    command: "python main.py",
    smokeTestSeconds: 2,
    maxRuntimeMinutes: 30,
    checkpointIntervalMinutes: 5,
    outputDirectory: "/output",
  },
  budget: { maxCredits: 3, warningThreshold: 0.8, autoStopAtLimit: true },
  scheduling: { qos: "standard" },
};

afterEach(() => {
  vi.unstubAllGlobals();
  setApiLang("zh");
});

describe("api client", () => {
  it("sends the active language on every request", async () => {
    const fetchMock = vi.fn(async () =>
      new Response(JSON.stringify({ templates: [] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    setApiLang("en");

    await api.templates();

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toContain("lang=en");
    expect((init.headers as Record<string, string>)["Accept-Language"]).toBe("en");
  });

  it("maps the error envelope into ApiError", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        new Response(
          JSON.stringify({
            error: { code: "budget_required", message: "A budget is required", action: "Enter one", field: "budget.maxCredits" },
          }),
          { status: 400, headers: { "Content-Type": "application/json" } },
        ),
      ),
    );

    await expect(api.submit(payload)).rejects.toMatchObject({
      code: "budget_required",
      status: 400,
      action: "Enter one",
      field: "budget.maxCredits",
    });
    await expect(api.submit(payload)).rejects.toBeInstanceOf(ApiError);
  });
});
