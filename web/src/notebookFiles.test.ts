import { describe, expect, it } from "vitest";
import { parseNotebook } from "./notebookFiles";

describe("parseNotebook", () => {
  it("parses code and markdown cells", () => {
    const parsed = parseNotebook(
      JSON.stringify({
        metadata: { kernelspec: { display_name: "Python 3" } },
        cells: [
          { cell_type: "markdown", source: ["# Title\n", "text"] },
          { cell_type: "code", source: ["print(1)\n"], outputs: [] },
          { cell_type: "code", source: "   " },
        ],
      }),
    );
    expect(parsed.name).toBe("Python 3");
    expect(parsed.cells).toEqual([
      { type: "markdown", source: "# Title\ntext" },
      { type: "code", source: "print(1)\n" },
    ]);
  });

  it("rejects malformed notebooks", () => {
    expect(() => parseNotebook("not json")).toThrow(/valid JSON/);
    expect(() => parseNotebook("{}")).toThrow(/cells/);
    expect(() => parseNotebook(JSON.stringify({ cells: [] }))).toThrow(/no non-empty cells/);
  });
});
