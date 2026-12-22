import { useEffect, useRef, useState } from "react";
import { ApiError, api, type Notebook, type NotebookCell, type SharedFile, type SharedFolder } from "../api";
import { Button, Chip, EmptyState, ErrorState, LoadingState, PageHeader, Panel } from "../components";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";
import { parseNotebook } from "../notebookFiles";

const GPUS = ["T4", "L4", "A100"];

export function Notebooks({ projectId }: { projectId: string }) {
  const { t } = useI18n();
  const state = usePolling(() => api.notebooks(projectId), [projectId], 5000);
  const shared = usePolling(api.sharedFolders, [], 15000);
  const [selectedId, setSelectedId] = useState("");
  const [loadedId, setLoadedId] = useState("");
  const [cells, setCells] = useState<NotebookCell[]>([]);
  const [name, setName] = useState("");
  const [gpu, setGpu] = useState("T4");
  const [runtime, setRuntime] = useState(30);
  const [budget, setBudget] = useState(5);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [openFolder, setOpenFolder] = useState<string | null>(null);
  const [folderFiles, setFolderFiles] = useState<SharedFile[]>([]);
  const fileInput = useRef<HTMLInputElement>(null);
  const folderRequest = useRef(0);

  const notebooks = state.data?.notebooks ?? [];
  const selected: Notebook | undefined = notebooks.find((notebook) => notebook.id === selectedId);

  useEffect(() => {
    if (selected && selected.id !== loadedId) {
      setLoadedId(selected.id);
      setCells(selected.cells);
      setName(selected.name);
      setGpu(selected.gpu);
      setRuntime(selected.maxRuntimeMinutes);
      setBudget(selected.maxCredits);
      setConfirmDelete(false);
    }
  }, [selected, loadedId]);

  const run = async (key: string, action: () => Promise<void>) => {
    setBusy(key);
    setError(null);
    setNotice(null);
    try {
      await action();
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : cause instanceof Error ? cause.message : String(cause));
    } finally {
      setBusy(null);
    }
  };

  const reload = () => {
    state.reload();
  };

  const create = () =>
    run("create", async () => {
      const book = await api.createNotebook({
        projectId,
        name: "Untitled notebook",
        cells: [{ type: "code", source: "import torch\nprint(torch.cuda.get_device_name(0))" }],
      });
      reload();
      setSelectedId(book.id);
    });

  const upload = async (file: File) => {
    if (file.size > 1 << 20) {
      setError(t("notebooks.fileTooLarge"));
      return;
    }
    await run("upload", async () => {
      const parsed = parseNotebook(await file.text());
      const book = await api.createNotebook({ projectId, name: parsed.name, cells: parsed.cells });
      reload();
      setSelectedId(book.id);
      setNotice(t("notebooks.importedNotebook"));
    });
  };

  const save = () =>
    run("save", async () => {
      if (!selected) return;
      await api.updateNotebook(selected.id, { name, cells, gpu, maxRuntimeMinutes: runtime, maxCredits: budget });
      reload();
      setNotice(t("notebooks.saved"));
    });

  const start = () =>
    run("start", async () => {
      if (!selected) return;
      await api.updateNotebook(selected.id, { name, cells, gpu, maxRuntimeMinutes: runtime, maxCredits: budget });
      await api.startNotebook(selected.id);
      reload();
      setNotice(t("notebooks.kernelStarted"));
    });

  const stop = () =>
    run("stop", async () => {
      if (!selected) return;
      await api.stopNotebook(selected.id);
      reload();
      setNotice(t("notebooks.kernelStopped"));
    });

  const runCell = (index: number) =>
    run(`cell:${index}`, async () => {
      if (!selected) return;
      await api.updateNotebook(selected.id, { name, cells, gpu, maxRuntimeMinutes: runtime, maxCredits: budget });
      const updated = await api.runNotebookCell(selected.id, index);
      setCells(updated.cells);
      reload();
    });

  const runAll = () =>
    run("run-all", async () => {
      if (!selected) return;
      await api.updateNotebook(selected.id, { name, cells, gpu, maxRuntimeMinutes: runtime, maxCredits: budget });
      const updated = await api.runAllNotebook(selected.id);
      setCells(updated.cells);
      reload();
    });

  const remove = () =>
    run("delete", async () => {
      if (!selected) return;
      await api.deleteNotebook(selected.id);
      setSelectedId("");
      setLoadedId("");
      setConfirmDelete(false);
      reload();
    });

  const showFolder = async (folder: SharedFolder) => {
    if (openFolder === folder.id) {
      folderRequest.current += 1;
      setOpenFolder(null);
      return;
    }
    const request = ++folderRequest.current;
    setOpenFolder(folder.id);
    try {
      const response = await api.sharedFiles(folder.id);
      if (folderRequest.current !== request) return;
      setFolderFiles(response.files);
    } catch (cause) {
      if (folderRequest.current !== request) return;
      setError(cause instanceof ApiError ? cause.message : String(cause));
    }
  };

  const importFile = (folder: SharedFolder, file: SharedFile) =>
    run(`import:${file.name}`, async () => {
      if (!selected) return;
      await api.importIntoNotebook(selected.id, folder.id, file.name);
      reload();
      setNotice(t("notebooks.fileImported", { name: file.name }));
    });

  if (state.error && !state.data) return <div className="page"><ErrorState message={state.error} onRetry={state.reload} /></div>;
  if (!state.data) return <div className="page"><LoadingState /></div>;

  return (
    <div className="page">
      <PageHeader
        kicker={`${notebooks.length} ${t("nav.notebooks")}`}
        title={t("notebooks.title")}
        subtitle={t("notebooks.subtitle")}
        action={
          <div className="page-head__actions">
            <input
              ref={fileInput}
              type="file"
              accept=".ipynb,application/json"
              hidden
              onChange={(event) => {
                const file = event.target.files?.[0];
                if (file) void upload(file);
                event.target.value = "";
              }}
            />
            <Button onClick={() => fileInput.current?.click()} loading={busy === "upload"}>
              {t("notebooks.upload")}
            </Button>
            <Button variant="primary" onClick={create} loading={busy === "create"}>
              {t("notebooks.new")}
            </Button>
          </div>
        }
      />

      {error && <p className="inline-error" role="alert">{error}</p>}
      {notice && <p className="notebook-notice" role="status">{notice}</p>}

      {!selected ? (
        notebooks.length === 0 ? (
          <Panel><EmptyState>{t("notebooks.empty")}</EmptyState></Panel>
        ) : (
          <div className="notebook-grid">
            {notebooks.map((book) => (
              <button
                key={book.id}
                type="button"
                className="notebook-card"
                onClick={() => setSelectedId(book.id)}
              >
                <div className="notebook-card__head">
                  <Chip tone={book.state === "running" ? "live" : book.state === "error" ? "bad" : "quiet"} dot>
                    {t(`notebooks.state.${book.state}`)}
                  </Chip>
                  <span className="mono">{book.gpu}</span>
                </div>
                <h3>{book.name}</h3>
                <p className="table-meta">
                  {book.cells.length} cells · {book.spentCredits.toFixed(2)} / {book.maxCredits.toFixed(2)} {t("common.credits")}
                </p>
              </button>
            ))}
          </div>
        )
      ) : (
        <>
          <div className="notebook-toolbar">
            <button type="button" className="back-link" onClick={() => { setSelectedId(""); setLoadedId(""); }}>
              ← {t("notebooks.all")}
            </button>
            <div className="notebook-toolbar__title">
              <input
                className="input notebook-name"
                value={name}
                onChange={(event) => setName(event.target.value)}
              />
              <Chip tone={selected.state === "running" ? "live" : selected.state === "error" ? "bad" : "quiet"} dot>
                {t(`notebooks.state.${selected.state}`)}
              </Chip>
            </div>
            <div className="notebook-toolbar__stats">
              <span>{t("common.spent")} <strong>{selected.spentCredits.toFixed(2)}</strong></span>
              <span>{t("common.hold")} <strong>{selected.holdCredits.toFixed(2)}</strong></span>
            </div>
            <div className="row-actions">
              <Button size="sm" onClick={save} loading={busy === "save"}>{t("notebooks.save")}</Button>
              {selected.state === "running" ? (
                <Button size="sm" variant="danger" onClick={stop} loading={busy === "stop"}>{t("notebooks.stop")}</Button>
              ) : (
                <Button size="sm" variant="primary" onClick={start} loading={busy === "start"}>{t("notebooks.start")}</Button>
              )}
              <Button size="sm" onClick={runAll} loading={busy === "run-all"} disabled={selected.state !== "running"}>
                {t("notebooks.runAll")}
              </Button>
              {confirmDelete ? (
                <>
                  <Button size="sm" variant="danger" onClick={remove} loading={busy === "delete"}>{t("notebooks.confirmDelete")}</Button>
                  <Button size="sm" onClick={() => setConfirmDelete(false)}>{t("notebooks.cancel")}</Button>
                </>
              ) : (
                <Button size="sm" variant="danger" onClick={() => setConfirmDelete(true)}>{t("notebooks.delete")}</Button>
              )}
            </div>
          </div>

          <div className="notebook-layout">
            <div className="notebook-main">
              <Panel title={t("notebooks.kernel")} subtitle={t("notebooks.kernelHint")}>
                <div className="notebook-kernel">
                  <label className="field">
                    <span className="field__label">{t("common.gpu")}</span>
                    <select className="select" value={gpu} onChange={(event) => setGpu(event.target.value)} disabled={selected.state === "running"}>
                      {GPUS.map((model) => <option key={model} value={model}>{model}</option>)}
                    </select>
                  </label>
                  <label className="field">
                    <span className="field__label">{t("notebooks.maxRuntime")}</span>
                    <input className="input" type="number" min={1} max={480} value={runtime}
                      onChange={(event) => setRuntime(Number(event.target.value))} disabled={selected.state === "running"} />
                  </label>
                  <label className="field">
                    <span className="field__label">{t("notebooks.maxCredits")}</span>
                    <input className="input" type="number" min={0.1} step={0.5} value={budget}
                      onChange={(event) => setBudget(Number(event.target.value))} disabled={selected.state === "running"} />
                  </label>
                  {selected.sessionName && <p className="panel__aside mono">{selected.sessionName}</p>}
                </div>
                {selected.lastError && <p className="inline-error">{selected.lastError}</p>}
              </Panel>

              <div className="notebook-cells">
                {cells.map((cell, index) => (
                  <article key={index} className={`notebook-cell notebook-cell--${cell.type}`}>
                    <header className="notebook-cell__head">
                      <span className="mono">[{index + 1}] {cell.type}</span>
                      <div className="row-actions">
                        {cell.type === "code" && (
                          <Button size="sm" onClick={() => runCell(index)} loading={busy === `cell:${index}`}
                            disabled={selected.state !== "running"}>
                            {t("notebooks.runCell")}
                          </Button>
                        )}
                        <Button size="sm" variant="danger" onClick={() => setCells(cells.filter((_, i) => i !== index))}>
                          {t("notebooks.removeCell")}
                        </Button>
                      </div>
                    </header>
                    <textarea
                      className="notebook-source mono"
                      value={cell.source}
                      onChange={(event) =>
                        setCells(cells.map((item, i) => (i === index ? { ...item, source: event.target.value } : item)))
                      }
                      rows={Math.max(3, cell.source.split("\n").length + 1)}
                      spellCheck={false}
                    />
                    {cell.outputs && cell.outputs.length > 0 && (
                      <pre className="notebook-output">{cell.outputs.join("\n")}</pre>
                    )}
                  </article>
                ))}
              </div>
              <div className="row-actions">
                <Button onClick={() => setCells([...cells, { type: "code", source: "" }])}>+ {t("notebooks.addCell")}</Button>
                <Button onClick={() => setCells([...cells, { type: "markdown", source: "## Notes" }])}>+ Markdown</Button>
              </div>
            </div>

            <aside className="notebook-side">
              <Panel title={t("notebooks.importTitle")} subtitle={t("notebooks.importHint")}>
                {shared.data?.folders.length ? (
                  <div className="shared-list">
                    {shared.data.folders.map((folder) => (
                      <div key={folder.id} className="shared-folder">
                        <button type="button" className="shared-folder__head" onClick={() => showFolder(folder)}>
                          <span>{folder.name}</span>
                          <span className="mono">{folder.provider}</span>
                        </button>
                        {openFolder === folder.id && (
                          <div className="shared-files">
                            {folderFiles.length === 0 ? (
                              <span className="table-meta">{t("notebooks.noSharedFiles")}</span>
                            ) : folderFiles.map((file) => (
                              <div key={file.name} className="shared-file">
                                <span className="mono">{file.name}</span>
                                <Button size="sm" onClick={() => importFile(folder, file)}
                                  loading={busy === `import:${file.name}`}
                                  disabled={selected.state !== "running"}>
                                  {t("notebooks.importFile")}
                                </Button>
                              </div>
                            ))}
                          </div>
                        )}
                      </div>
                    ))}
                  </div>
                ) : (
                  <EmptyState>{t("notebooks.noSharedFolders")}</EmptyState>
                )}
                {selected.importedFiles && selected.importedFiles.length > 0 && (
                  <p className="panel__aside">
                    {t("notebooks.importedFiles")}: {selected.importedFiles.join(", ")}
                  </p>
                )}
              </Panel>
            </aside>
          </div>
        </>
      )}
    </div>
  );
}
