import { describe, expect, it } from "vitest";
import { formatCredits, formatMinutes, formatPercent, pickText, stateTone } from "./format";

describe("format", () => {
  it("formats credits with a stable precision", () => {
    expect(formatCredits(3.456, "en")).toBe("3.46");
    expect(formatCredits(0.0421, "en")).toBe("0.042");
    expect(formatCredits(0, "zh")).toBe("0.00");
  });

  it("formats percentages from fractions", () => {
    expect(formatPercent(0.92, "en")).toBe("92%");
    expect(formatPercent(0.345, "zh")).toBe("35%");
  });

  it("formats minutes in both languages", () => {
    expect(formatMinutes(18.5, "en")).toContain("min");
    expect(formatMinutes(18.5, "zh")).toContain("分钟");
  });

  it("picks bilingual text with fallback", () => {
    expect(pickText({ zh: "中文", en: "English" }, "en")).toBe("English");
    expect(pickText({ zh: "中文", en: "" }, "en")).toBe("中文");
    expect(pickText(undefined, "zh")).toBe("");
  });

  it("maps state tone for the console", () => {
    expect(stateTone("RUNNING")).toBe("live");
    expect(stateTone("QUEUED")).toBe("warm");
    expect(stateTone("FAILED")).toBe("bad");
    expect(stateTone("SUCCEEDED")).toBe("quiet");
  });
});
