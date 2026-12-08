import { api } from "../api";
import { Button, Chip, EmptyState, ErrorState, LoadingState, Meter, PageHeader, Panel, Stat } from "../components";
import { formatCredits, formatMinutes, stateTone, timeAgo } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";
import { Link } from "../router";

export function Workbench({ projectId, navigate }: { projectId: string; navigate: (to: string) => void }) {
  const { t, lang } = useI18n();
  const state = usePolling(() => api.overview(projectId), [projectId, lang]);
  const overview = state.data;

  if (state.error && !overview) {
    return (
      <div className="page">
        <ErrorState message={state.error} onRetry={state.reload} />
      </div>
    );
  }
  if (!overview) {
    return (
      <div className="page">
        <LoadingState />
      </div>
    );
  }

  const wallet = overview.wallet;
  const topJob = overview.active[0] ?? overview.recent[0];
  const nextLine = overview.active.length > 0
    ? overview.active[0].nextAction
    : overview.queue.length > 0
      ? overview.queue[0].pendingReason.action
      : t("workbench.idle");

  return (
    <div className="page">
      <PageHeader
        kicker={`${overview.project.name} · ${t("workbench.tick", { n: overview.tick })}`}
        title={t("workbench.title")}
        subtitle={t("workbench.subtitle")}
        action={
          <div className="page-head__actions">
            <Chip tone="live" dot>
              {t("header.live")}
            </Chip>
            <Button variant="primary" onClick={() => navigate("/submit")}>
              {t("nav.submit")}
            </Button>
          </div>
        }
      />

      <div className="next-band">
        <span className="next-band__label">{t("workbench.next")}</span>
        <p className="next-band__text">{nextLine}</p>
        {topJob && (
          <Link to={`/jobs/${topJob.id}`} navigate={navigate} className="next-band__link">
            {topJob.displayName} →
          </Link>
        )}
      </div>

      <section className="wallet-strip">
        <Stat label={t("common.available")} value={formatCredits(wallet.available, lang)} unit={t("common.credits")} />
        <Stat label={t("common.reserved")} value={formatCredits(wallet.reserved, lang)} unit={t("common.credits")} tone="copper" />
        <Stat label={t("common.spent")} value={formatCredits(wallet.spent, lang)} unit={t("common.credits")} />
        <Stat label={t("workbench.usageToday")} value={formatCredits(overview.usageTodayCredits, lang)} unit={t("common.credits")} />
        <div className="wallet-strip__note">
          <Meter
            value={wallet.granted > 0 ? wallet.reserved / wallet.granted : 0}
            label={t("workbench.wallet")}
            hint={`${formatCredits(wallet.reserved, lang)} / ${formatCredits(wallet.granted, lang)}`}
            tone="copper"
          />
          <p>{t("workbench.walletNote")}</p>
        </div>
      </section>

      <div className="workbench-columns">
        <div className="workbench-column">
        <Panel
          title={t("workbench.queue")}
          subtitle={t("queue.subtitle")}
          action={
            <Link to="/queue" navigate={navigate} className="text-link">
              {t("workbench.openQueue")}
            </Link>
          }
        >
          {overview.queue.length === 0 ? (
            <SettledList
              jobs={overview.recent.filter((job) =>
                ["SUCCEEDED", "FAILED", "CANCELLED", "EXPIRED"].includes(job.state),
              )}
              navigate={navigate}
            />
          ) : (
            <div className="queue-list">
              {overview.queue.slice(0, 4).map((item) => (
                <div className="queue-row" key={item.jobId}>
                  <span className="queue-row__position">{String(item.position).padStart(2, "0")}</span>
                  <div className="queue-row__body">
                    <div className="queue-row__title">
                      <Link to={`/jobs/${item.jobId}`} navigate={navigate} className="text-link">
                        {item.displayName}
                      </Link>
                      <Chip tone={stateTone(item.state)}>{item.stateMessage}</Chip>
                    </div>
                    <p className="queue-row__reason">{item.pendingReason.message}</p>
                  </div>
                  <div className="queue-row__numbers">
                    <span className="mono">{item.priority.total.toFixed(1)}</span>
                    <span className="muted">
                      {formatCredits(item.estimatedCredits, lang)} {t("common.credits")}
                    </span>
                  </div>
                </div>
              ))}
            </div>
          )}
        </Panel>

        <Panel
          title={t("workbench.active")}
          subtitle={t("jobs.subtitle")}
          action={
            <Link to="/jobs" navigate={navigate} className="text-link">
              {t("workbench.openJobs")}
            </Link>
          }
        >
          {overview.active.length === 0 ? (
            <EmptyState>{t("workbench.activeEmpty")}</EmptyState>
          ) : (
            <div className="run-list">
              {overview.active.map((job) => (
                <article className="run" key={job.id}>
                  <div className="run__head">
                    <div>
                      <Link to={`/jobs/${job.id}`} navigate={navigate} className="run__title">
                        {job.displayName}
                      </Link>
                      <p className="run__meta">
                        {job.attempts.at(-1)?.gpu ?? "—"} · {job.submittedBy} ·{" "}
                        {job.session ? job.session.state : job.stateMessage}
                      </p>
                    </div>
                    <Chip tone={stateTone(job.state)} dot>
                      {job.stateMessage}
                    </Chip>
                  </div>
                  <Meter
                    value={job.progress}
                    label={`${Math.round(job.progress * 100)}%`}
                    hint={
                      job.remainingMinutes > 0
                        ? `${formatMinutes(job.remainingMinutes, lang)} ${t("common.wait")}`
                        : "—"
                    }
                    tone="green"
                  />
                  <div className="run__foot">
                    <span>
                      {t("common.spent")} {formatCredits(job.spentCredits, lang)} /{" "}
                      {formatCredits(job.budget.maxCredits, lang)}
                    </span>
                    <span className="muted">{job.nextAction}</span>
                  </div>
                </article>
              ))}
            </div>
          )}
        </Panel>

        </div>
        <div className="workbench-column">
        <Panel title={t("workbench.inventory")} subtitle={t("resources.agents")}>
          <div className="inventory">
            {overview.gpus.map((gpu) => (
              <div className="inventory__row" key={gpu.model}>
                <div className="inventory__model">
                  <strong>{gpu.label}</strong>
                  <span>{gpu.vramGb} GB</span>
                </div>
                <div className="inventory__dots" aria-label={`${gpu.stock} ${t("common.stock")}`}>
                  {Array.from({ length: Math.max(1, Math.min(gpu.stock + 1, 6)) }).map((_, index) => (
                    <span
                      key={index}
                      className={`inventory__dot ${index < gpu.stock ? "is-free" : "is-busy"}`}
                    />
                  ))}
                </div>
                <div className="inventory__meta">
                  <span className="mono">{gpu.stock}</span>
                  <span>{formatCredits(gpu.ratePerMinute, lang)}{t("common.perMinute")}</span>
                </div>
              </div>
            ))}
          </div>
        </Panel>

        <Panel title={t("workbench.events")}>
          {state.data && state.data.queue.length === 0 && state.data.active.length === 0 && (
            <p className="panel__aside">{t("workbench.idle")}</p>
          )}
          <EventFeed projectId={projectId} />
        </Panel>
        </div>
      </div>
    </div>
  );
}

function SettledList({ jobs, navigate }: { jobs: { id: string; displayName: string; state: string; stateMessage: string; spentCredits: number }[]; navigate: (to: string) => void }) {
  const { t, lang } = useI18n();
  if (jobs.length === 0) return <EmptyState>{t("workbench.queueEmpty")}</EmptyState>;
  return (
    <div className="queue-list">
      <p className="settled-label">{t("workbench.recent")}</p>
      {jobs.slice(0, 4).map((job) => (
        <div className="settled-row" key={job.id}>
          <Chip tone={stateTone(job.state)}>{job.stateMessage}</Chip>
          <Link to={`/jobs/${job.id}`} navigate={navigate} className="text-link">
            {job.displayName}
          </Link>
          <span className="mono muted">{formatCredits(job.spentCredits, lang)}</span>
        </div>
      ))}
    </div>
  );
}

function EventFeed({ projectId }: { projectId: string }) {
  const { t, lang } = useI18n();
  const state = usePolling(() => api.events(12), [projectId, lang], 4000);
  const events = state.data?.events ?? [];
  if (state.error) return <EmptyState>{state.error}</EmptyState>;
  if (events.length === 0) return <EmptyState>{t("workbench.eventsEmpty")}</EmptyState>;
  return (
    <ol className="event-feed">
      {events.slice(0, 8).map((event) => (
        <li key={event.id}>
          <span className="event-feed__time">{timeAgo(event.at, lang)}</span>
          <span className="event-feed__message">{event.message}</span>
          {event.jobId && <span className="event-feed__job mono">{event.jobId.slice(-6)}</span>}
        </li>
      ))}
    </ol>
  );
}
