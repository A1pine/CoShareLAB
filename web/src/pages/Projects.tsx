import { api } from "../api";
import { Button, Chip, EmptyState, ErrorState, LoadingState, PageHeader, Panel, Stat } from "../components";
import { formatCredits } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";

export function Projects({ projectId, onSelect }: { projectId: string; onSelect: (id: string) => void }) {
  const { t, lang } = useI18n();
  const state = usePolling(api.projects, [lang], 15000);
  const templatesState = usePolling(api.templates, [lang], 30000);
  const overview = usePolling(() => api.overview(projectId), [projectId, lang], 8000);

  if (state.error && !state.data) return <div className="page"><ErrorState message={state.error} onRetry={state.reload} /></div>;
  if (!state.data) return <div className="page"><LoadingState /></div>;

  const projects = state.data.projects;
  const templates = templatesState.data?.templates ?? [];
  const wallet = overview.data?.wallet;

  return (
    <div className="page">
      <PageHeader kicker={`${projects.length} ${t("nav.projects")}`} title={t("projects.title")} subtitle={t("projects.subtitle")} />

      {projects.length === 0 ? (
        <Panel><EmptyState>{t("projects.empty")}</EmptyState></Panel>
      ) : (
        <div className="project-grid">
          {projects.map((project) => (
            <article key={project.id} className={`project-card ${project.id === projectId ? "is-active" : ""}`}>
              <header className="project-card__head">
                <div>
                  <h2>{project.name}</h2>
                  <p className="mono">{project.id}</p>
                </div>
                {project.id === projectId ? (
                  <Chip tone="copper" dot>{t("workbench.title")}</Chip>
                ) : (
                  <Button size="sm" onClick={() => onSelect(project.id)}>{t("projects.select")}</Button>
                )}
              </header>

              <dl className="definition definition--tight">
                <div><dt>{t("projects.concurrency")}</dt><dd>{project.concurrencyLimit}</dd></div>
                <div><dt>{t("projects.daily")}</dt><dd>{formatCredits(project.dailyCreditLimit, lang)}</dd></div>
                <div><dt>{t("projects.retention")}</dt><dd>{project.retentionDays} d</dd></div>
                <div><dt>{t("projects.defaultQos")}</dt><dd>{t(`qos.${project.defaultQos}`)}</dd></div>
                <div><dt>{t("projects.allowed")}</dt><dd>{project.allowedGpus.join(" · ") || t("common.all")}</dd></div>
              </dl>

              <div className="project-card__members">
                <span className="project-card__label">{t("projects.members")}</span>
                <div className="member-list">
                  {project.members.map((member) => (
                    <span key={member.userId} className="member" title={member.role}>
                      <span className="member__avatar">{member.name.slice(0, 1)}</span>
                      {member.name}
                    </span>
                  ))}
                </div>
              </div>

              {project.id === projectId && wallet && (
                <div className="project-card__wallet">
                  <Stat label={t("common.available")} value={formatCredits(wallet.available, lang)} unit={t("common.credits")} />
                  <Stat label={t("common.reserved")} value={formatCredits(wallet.reserved, lang)} unit={t("common.credits")} tone="copper" />
                  <Stat label={t("common.spent")} value={formatCredits(wallet.spent, lang)} unit={t("common.credits")} />
                </div>
              )}
            </article>
          ))}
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
