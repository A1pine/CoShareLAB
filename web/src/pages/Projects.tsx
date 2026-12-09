import { useState, type FormEvent } from "react";
import { ApiError, api, type Project } from "../api";
import { useAuth } from "../auth";
import { Button, Chip, EmptyState, ErrorState, LoadingState, PageHeader, Panel, Stat } from "../components";
import { formatCredits } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";

type Visibility = "public" | "private";

export function Projects({ projectId, onSelect }: { projectId: string; onSelect: (id: string) => void }) {
  const { t, lang } = useI18n();
  const { user } = useAuth();
  const state = usePolling(api.projects, [lang, user?.username], 15000);
  const templatesState = usePolling(api.templates, [lang], 30000);
  const overview = usePolling(() => api.overview(projectId), [projectId, lang], 8000);
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);
  const [memberDrafts, setMemberDrafts] = useState<Record<string, string>>({});
  const [draft, setDraft] = useState({ name: "", description: "", visibility: "private" as Visibility });
  const [editDraft, setEditDraft] = useState({ name: "", description: "", visibility: "private" as Visibility });

  const run = async (key: string, action: () => Promise<void>) => {
    setBusy(key);
    setError(null);
    try {
      await action();
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : cause instanceof Error ? cause.message : String(cause));
    } finally {
      setBusy(null);
    }
  };

  const create = async (event: FormEvent) => {
    event.preventDefault();
    await run("create", async () => {
      const project = await api.createProject(draft);
      setDraft({ name: "", description: "", visibility: "private" });
      setCreating(false);
      state.reload();
      onSelect(project.id);
      window.dispatchEvent(new Event("cosharelab:projects-changed"));
    });
  };

  const startEdit = (project: Project) => {
    setEditing(project.id);
    setEditDraft({
      name: project.name,
      description: project.description ?? "",
      visibility: project.visibility === "public" ? "public" : "private",
    });
  };

  const saveEdit = async (event: FormEvent, project: Project) => {
    event.preventDefault();
    await run(`edit:${project.id}`, async () => {
      await api.updateProject(project.id, editDraft);
      setEditing(null);
      state.reload();
      window.dispatchEvent(new Event("cosharelab:projects-changed"));
    });
  };

  const toggleVisibility = (project: Project) =>
    run(`visibility:${project.id}`, async () => {
      await api.updateProject(project.id, {
        visibility: project.visibility === "public" ? "private" : "public",
      });
      state.reload();
      window.dispatchEvent(new Event("cosharelab:projects-changed"));
    });

  const addMember = async (event: FormEvent, project: Project) => {
    event.preventDefault();
    const username = (memberDrafts[project.id] ?? "").trim();
    if (!username) return;
    await run(`member:${project.id}`, async () => {
      await api.addProjectMember(project.id, username);
      setMemberDrafts((current) => ({ ...current, [project.id]: "" }));
      state.reload();
    });
  };

  const removeMember = (project: Project, username: string) =>
    run(`member:${project.id}`, async () => {
      await api.removeProjectMember(project.id, username);
      state.reload();
    });

  const remove = (project: Project) =>
    run(`delete:${project.id}`, async () => {
      await api.deleteProject(project.id);
      setConfirmDelete(null);
      state.reload();
      window.dispatchEvent(new Event("cosharelab:projects-changed"));
    });

  if (state.error && !state.data) return <div className="page"><ErrorState message={state.error} onRetry={state.reload} /></div>;
  if (!state.data) return <div className="page"><LoadingState /></div>;

  const projects = state.data.projects;
  const templates = templatesState.data?.templates ?? [];
  const wallet = overview.data?.wallet;

  return (
    <div className="page">
      <PageHeader
        kicker={`${projects.length} ${t("nav.projects")}`}
        title={t("projects.title")}
        subtitle={t("projects.subtitle")}
        action={
          <Button variant="primary" onClick={() => setCreating((value) => !value)}>
            {creating ? t("projects.cancel") : t("projects.create")}
          </Button>
        }
      />

      {error && <p className="inline-error" role="alert">{t("projects.error")}: {error}</p>}

      {creating && (
        <Panel title={t("projects.create")} subtitle={t("projects.createHint")} tone="accent">
          <form className="project-form" onSubmit={create}>
            <label className="field">
              <span className="field__label">{t("projects.name")}</span>
              <input
                className="input"
                value={draft.name}
                placeholder={t("projects.namePlaceholder")}
                maxLength={64}
                required
                onChange={(event) => setDraft({ ...draft, name: event.target.value })}
              />
            </label>
            <label className="field">
              <span className="field__label">{t("projects.description")}</span>
              <input
                className="input"
                value={draft.description}
                placeholder={t("projects.descriptionPlaceholder")}
                maxLength={500}
                onChange={(event) => setDraft({ ...draft, description: event.target.value })}
              />
            </label>
            <VisibilityChoice
              value={draft.visibility}
              onChange={(visibility) => setDraft({ ...draft, visibility })}
            />
            <Button type="submit" variant="primary" loading={busy === "create"}>
              {t("projects.createAction")}
            </Button>
          </form>
        </Panel>
      )}

      {projects.length === 0 ? (
        <Panel><EmptyState>{t("projects.empty")}</EmptyState></Panel>
      ) : (
        <div className="project-grid">
          {projects.map((project) => {
            const owned = project.ownerId === user?.username;
            const visibility: Visibility = project.visibility === "public" ? "public" : "private";
            return (
              <article key={project.id} className={`project-card ${project.id === projectId ? "is-active" : ""}`}>
                <header className="project-card__head">
                  <div>
                    <h2>{project.name}</h2>
                    <p className="mono">{project.id}</p>
                  </div>
                  <div className="project-card__badges">
                    <Chip tone={visibility === "public" ? "live" : "quiet"}>
                      {t(`projects.${visibility}`)}
                    </Chip>
                    {project.id === projectId && <Chip tone="copper" dot>{t("projects.selectedProject")}</Chip>}
                  </div>
                </header>

                {project.description && <p className="project-card__desc">{project.description}</p>}

                {editing === project.id ? (
                  <form className="project-form project-form--inline" onSubmit={(event) => saveEdit(event, project)}>
                    <label className="field">
                      <span className="field__label">{t("projects.name")}</span>
                      <input
                        className="input"
                        value={editDraft.name}
                        maxLength={64}
                        onChange={(event) => setEditDraft({ ...editDraft, name: event.target.value })}
                      />
                    </label>
                    <label className="field">
                      <span className="field__label">{t("projects.description")}</span>
                      <input
                        className="input"
                        value={editDraft.description}
                        maxLength={500}
                        onChange={(event) => setEditDraft({ ...editDraft, description: event.target.value })}
                      />
                    </label>
                    <VisibilityChoice
                      value={editDraft.visibility}
                      onChange={(next) => setEditDraft({ ...editDraft, visibility: next })}
                    />
                    <div className="row-actions">
                      <Button type="submit" size="sm" variant="primary" loading={busy === `edit:${project.id}`}>
                        {t("projects.save")}
                      </Button>
                      <Button size="sm" onClick={() => setEditing(null)}>{t("projects.cancel")}</Button>
                    </div>
                  </form>
                ) : (
                  <>
                    <dl className="definition definition--tight">
                      <div><dt>{t("projects.concurrency")}</dt><dd>{project.concurrencyLimit}</dd></div>
                      <div><dt>{t("projects.daily")}</dt><dd>{formatCredits(project.dailyCreditLimit, lang)}</dd></div>
                      <div><dt>{t("projects.retention")}</dt><dd>{project.retentionDays} d</dd></div>
                      <div><dt>{t("projects.defaultQos")}</dt><dd>{t(`qos.${project.defaultQos}`)}</dd></div>
                      <div><dt>{t("projects.allowed")}</dt><dd>{project.allowedGpus.join(" · ") || t("common.all")}</dd></div>
                      <div><dt>{t("projects.owner")}</dt><dd>@{project.ownerId}{owned ? ` · ${t("projects.you")}` : ""}</dd></div>
                    </dl>

                    <div className="project-card__members">
                      <span className="project-card__label">
                        {visibility === "private" ? t("projects.collaborators") : t("projects.members")}
                      </span>
                      <div className="member-list">
                        {project.members.map((member) => (
                          <span key={member.userId} className="member" title={member.role}>
                            <span className="member__avatar">{member.name.slice(0, 1)}</span>
                            {member.name}
                            {owned && visibility === "private" && member.userId !== project.ownerId && (
                              <button
                                type="button"
                                className="member__remove"
                                title={t("projects.remove")}
                                aria-label={`${t("projects.remove")} ${member.name}`}
                                onClick={() => removeMember(project, member.userId)}
                              >
                                ×
                              </button>
                            )}
                          </span>
                        ))}
                      </div>
                      <p className="member-hint">
                        {visibility === "private" ? t("projects.collaboratorsHint") : t("projects.publicMembers")}
                      </p>
                      {owned && visibility === "private" && (
                        <form className="member-add" onSubmit={(event) => addMember(event, project)}>
                          <input
                            className="input input--member"
                            value={memberDrafts[project.id] ?? ""}
                            placeholder={t("projects.memberUsername")}
                            onChange={(event) =>
                              setMemberDrafts((current) => ({ ...current, [project.id]: event.target.value }))
                            }
                          />
                          <Button type="submit" size="sm" loading={busy === `member:${project.id}`}>
                            {t("projects.add")}
                          </Button>
                        </form>
                      )}
                    </div>

                    {project.id === projectId && wallet && (
                      <div className="project-card__wallet">
                        <Stat label={t("common.available")} value={formatCredits(wallet.available, lang)} unit={t("common.credits")} />
                        <Stat label={t("common.reserved")} value={formatCredits(wallet.reserved, lang)} unit={t("common.credits")} tone="copper" />
                        <Stat label={t("common.spent")} value={formatCredits(wallet.spent, lang)} unit={t("common.credits")} />
                      </div>
                    )}

                    <div className="project-card__actions">
                      {project.id !== projectId && (
                        <Button size="sm" onClick={() => onSelect(project.id)}>{t("projects.select")}</Button>
                      )}
                      {owned && (
                        <>
                          <Button size="sm" onClick={() => startEdit(project)}>{t("projects.edit")}</Button>
                          <Button size="sm" onClick={() => toggleVisibility(project)} loading={busy === `visibility:${project.id}`}>
                            {visibility === "public" ? t("projects.makePrivate") : t("projects.makePublic")}
                          </Button>
                          {confirmDelete === project.id ? (
                            <>
                              <Button size="sm" variant="danger" onClick={() => remove(project)} loading={busy === `delete:${project.id}`}>
                                {t("projects.deleteConfirm")}
                              </Button>
                              <Button size="sm" onClick={() => setConfirmDelete(null)}>{t("projects.cancel")}</Button>
                            </>
                          ) : (
                            <Button size="sm" variant="danger" onClick={() => setConfirmDelete(project.id)}>
                              {t("projects.delete")}
                            </Button>
                          )}
                        </>
                      )}
                    </div>
                    {!owned && <p className="panel__aside">{t("projects.managedHint")}</p>}
                  </>
                )}
              </article>
            );
          })}
        </div>
      )}

      <Panel title={t("projects.templates")} subtitle={t("projects.templatesHint")}>
        {templates.length === 0 ? (
          <EmptyState>{t("common.empty")}</EmptyState>
        ) : (
          <div className="template-grid">
            {templates.map((template) => (
              <article key={template.id} className="template-card">
                <div className="template-card__head">
                  <Chip tone="quiet">{template.category}</Chip>
                  <span className="mono">{template.baseMinutes} {t("common.minutes")}</span>
                </div>
                <h3>{template.name}</h3>
                <p>{template.summary}</p>
                <div className="template-card__facts">
                  <span>{t("submit.minVram")} {template.minVramGb} GB</span>
                  <span>{template.checkpointMinutes} min · {t("submit.checkpoint")}</span>
                  <span>{template.defaultGpus.join(" / ")}</span>
                </div>
              </article>
            ))}
          </div>
        )}
      </Panel>
    </div>
  );
}

function VisibilityChoice({
  value,
  onChange,
}: {
  value: Visibility;
  onChange: (value: Visibility) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="field">
      <span className="field__label">{t("projects.visibility")}</span>
      <div className="visibility-choice">
        {(["private", "public"] as Visibility[]).map((option) => (
          <button
            key={option}
            type="button"
            className={`visibility-choice__item ${value === option ? "is-active" : ""}`}
            onClick={() => onChange(option)}
          >
            <strong>{t(`projects.${option}`)}</strong>
            <small>{t(`projects.${option}Hint`)}</small>
          </button>
        ))}
      </div>
    </div>
  );
}
