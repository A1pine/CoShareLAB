import { describe, expect, it } from "vitest";
import { dictionaries, translate } from "./i18n";

function placeholders(value: string): string[] {
  return [...value.matchAll(/\{(\w+)\}/g)].map((match) => match[1]).sort();
}

describe("i18n dictionaries", () => {
  it("has the same keys in both languages", () => {
    const zh = Object.keys(dictionaries.zh).sort();
    const en = Object.keys(dictionaries.en).sort();
    expect(en).toEqual(zh);
  });

  it("uses the same placeholders in both languages", () => {
    for (const key of Object.keys(dictionaries.zh)) {
      expect(placeholders(dictionaries.en[key])).toEqual(placeholders(dictionaries.zh[key]));
    }
  });

  it("interpolates and falls back to the key", () => {
    expect(translate("en", "submit.stepOf", { n: 2 })).toBe("Step 2 of 3");
    expect(translate("zh", "submit.stepOf", { n: 2 })).toBe("第 2 / 3 步");
    expect(translate("en", "missing.key")).toBe("missing.key");
    expect(translate("en", "errors.load", { message: "boom" })).toContain("boom");
  });

  it("keeps every template state covered by a next action", () => {
    for (const key of ["QUEUED", "RUNNING", "FAILED", "SUCCEEDED", "EXPIRED"]) {
      expect(dictionaries.en[`next.${key}`]).toBeTruthy();
    }
  });
});
