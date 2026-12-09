import { useMemo, useState } from "react";
import { api, type Job } from "../api";
import { Button, Chip, EmptyState, ErrorState, LoadingState, PageHeader, Panel } from "../components";
import { formatCredits, formatDateTime, stateTone } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";
import { Link } from "../router";

const ACTIVE = ["CLAIMING", "OFFERED", "STARTING", "SMOKE_TEST", "RUNNING", "CHECKPOINTING", "FINALIZING"];
const QUEUED = ["QUEUED", "WAITING_BUDGET"];
const FINISHED = ["SUCCEEDED", "FAILED", "CANCELLED", "EXPIRED"];

type Filter = "all" | "active" | "queued" | "finished";

export function Jobs({ projectId, navigate }: { projectId: string; navigate: (to: string) => void }) {
  const { t, lang } = useI18n();
  const state = usePolling(() => api.jobs(projectId), [projectId, lang], 2500);
  const [filter, setFilter] = useState<Filter>("all");

  const jobs = useMemo(() => {
    const all = state.data?.jobs ?? [];
    if (filter === "active") return all.filter((job) => ACTIVE.includes(job.state));
    if (filter === "queued") return all.filter((job) => QUEUED.includes(job.state));
    if (filter === "finished") return all.filter((job) => FINISHED.includes(job.state));
    return all;
  }, [state.data, filter]);

  if (state.error && !state.data) return <div className="page"><ErrorState message={state.error} onRetry={state.reload} /></div>;
  if (!state.data) return <div className="page"><LoadingState /></div>;

  const counts: Record<Filter, number> = {
    all: state.data.jobs.length,
    active: state.data.jobs.filter((job) => ACTIVE.includes(job.state)).length,
    queued: state.data.jobs.filter((job) => QUEUED.includes(job.state)).length,
    finished: state.data.jobs.filter((job) => FINISHED.includes(job.state)).length,
  };

  return (
    <div className="page">
      <PageHeader
        kicker={`${counts.all} ${t("nav.jobs")}`}
        title={t("jobs.title")}
        subtitle={t("jobs.subtitle")}
        action={<Button variant="primary" onClick={() => navigate("/submit")}>{t("nav.submit")}</Button>}
      />

      <div className="filters" role="tablist" aria-label={t("jobs.title")}>
        {(["all", "active", "queued", "finished"] as Filter[]).map((key) => (
          <button
            key={key}
            type="button"
            role="tab"
            aria-selected={filter === key}
            className={`filters__item ${filter === key ? "is-active" : ""}`}
            onClick={() => setFilter(key)}
          >
            {t(`jobs.filter.${key}`)}
            <span className="filters__count">{counts[key]}</span>
          </button>
        ))}
      </div>

      {jobs.length === 0 ? (
        <Panel><EmptyState>{t("jobs.empty")}</EmptyState></Panel>
      ) : (
        <Panel className="table-panel">
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("jobs.table.job")}</th>
                <th>{t("common.state")}</th>
                <th className="is-numeric">{t("jobs.table.priority")}</th>
                <th className="is-numeric">{t("jobs.table.spent")}</th>
                <th>{t("jobs.table.created")}</th>
                <th>{t("workbench.next")}</th>
              </tr>
            </thead>
            <tbody>
              {jobs.map((job) => (
                <JobRow key={job.id} job={job} navigate={navigate} />
              ))}
            </tbody>
          </table>
        </Panel>
      )}
    </div>
  );
}

function JobRow({ job, navigate }: { job: Job; navigate: (to: string) => void }) {
  const { lang } = useI18n();
  return (
    <tr>
      <td>
        <Link to={`/jobs/${job.id}`} navigate={navigate} className="table-title">
          {job.displayName}
        </Link>
        <span className="table-meta">{job.submittedBy} · {job.templateId}</span>
      </td>
      <td>
        <Chip tone={stateTone(job.state)} dot>{job.stateMessage}</Chip>
      </td>
      <td className="is-numeric mono">{job.priority ? job.priority.total.toFixed(1) : "—"}</td>
      <td className="is-numeric mono">
        {formatCredits(job.spentCredits, lang)}
        <span className="table-meta"> / {formatCredits(job.budget.maxCredits, lang)}</span>
      </td>
      <td><span className="table-meta">{formatDateTime(job.createdAt, lang)}</span></td>
      <td className="table-action">{job.nextAction}</td>
    </tr>
  );
}
