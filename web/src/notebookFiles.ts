import type { NotebookCell } from "./api";

export interface ParsedNotebook {
  name: string;
  cells: NotebookCell[];
}

/** Parse an uploaded .ipynb into the small cell model used by the console.
 * Throws a human-readable error for malformed files. */
export function parseNotebook(raw: string): ParsedNotebook {
  let json: unknown;
  try {
    json = JSON.parse(raw);
  } catch {
    throw new Error("Notebook is not valid JSON");
  }
  if (!json || typeof json !== "object") throw new Error("Notebook JSON must be an object");
  const record = json as Record<string, unknown>;
  const rawCells = record.cells;
  if (!Array.isArray(rawCells)) throw new Error("Notebook has no cells array");

  const cells: NotebookCell[] = [];
  for (const entry of rawCells) {
    if (!entry || typeof entry !== "object") continue;
    const cell = entry as Record<string, unknown>;
    const type = cell.cell_type === "markdown" ? "markdown" : "code";
    const source = Array.isArray(cell.source)
      ? cell.source.join("")
      : typeof cell.source === "string"
        ? cell.source
        : "";
    if (source.trim() === "") continue;
    cells.push({ type, source });
  }
  if (cells.length === 0) throw new Error("Notebook contains no non-empty cells");

  const metadata = record.metadata as Record<string, unknown> | undefined;
  const kernelspec = metadata?.kernelspec as Record<string, unknown> | undefined;
  const displayName = typeof kernelspec?.display_name === "string" ? kernelspec.display_name : "";
  const name = typeof record.name === "string" && record.name.trim() ? record.name.trim() : displayName || "Imported notebook";
  return { name, cells };
}
