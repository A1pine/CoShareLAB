import { useState } from "react";
import { api, type ActionName } from "../api";
import { Button, Chip, EmptyState, ErrorState, LoadingState, Meter, PageHeader, Panel, Stat } from "../components";
import { formatCredits, formatDateTime, formatMinutes, stateTone } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";
import { Link } from "../router";

const ACTIVE = ["QUEUED", "WAITING_BUDGET", "CLAIMING", "OFFERED", "STARTING", "SMOKE_TEST", "RUNNING", "CHECKPOINTING", "FINALIZING"];

export function JobDetail({ jobId, navigate }: { jobId: string; navigate: (to: string) => void }) {
  const { t, lang } = useI18n();
  const state = usePolling(() => api.job(jobId), [jobId, lang], 2000);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const job = state.data;

  const act = async (action: ActionName) => {
    setBusy(action);
    setError(null);
    try {
      await api.act(jobId, action);
      state.reload();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setBusy(null);
    }
  };

  if (state.error && !job) return <div className="page"><ErrorState message={state.error} onRetry={state.reload} /></div>;
  if (!job) return <div className="page"><LoadingState /></div>;

  const finished = ["SUCCEEDED", "FAILED", "CANCELLED", "EXPIRED"].includes(job.state);
  const canCheckpoint = job.state === "RUNNING";
  const canPreempt = job.state === "RUNNING" && job.resource.allowPreemption;
  const canAdjust = !finished;

  return (
    <div className="page">
      <button type="button" className="back-link" onClick={() => navigate("/jobs")}>
        ← {t("jobs.detail.back")}
      </button>

      <PageHeader
        kicker={`${job.id} · ${job.templateId}`}
        title={job.displayName}
        subtitle={`${job.submittedBy} · ${formatDateTime(job.createdAt, lang)} · ${t(`qos.${job.scheduling.qos}`)}`}
        action={
          <div className="page-head__actions">
            <Chip tone={stateTone(job.state)} dot>{job.stateMessage}</Chip>
            <span className="mono priority-badge">{t("common.priority")} {job.priority?.total.toFixed(1) ?? "—"}</span>
          </div>
        }
      />

      <div className="next-band">
        <span className="next-band__label">{t("jobs.detail.next")}</span>
        <p className="next-band__text">{job.nextAction}</p>
        {job.pendingReason && <span className="next-band__link">{job.pendingReason.message}</span>}
      </div>

      {error && <p className="inline-error" role="alert">{t("errors.action", { message: error })}</p>}

      <div className="detail-grid">
        <div className="detail-grid__main">
          <Panel title={t("jobs.detail.timeline")} subtitle={job.nextAction}>
            <ol className="timeline">
              {[...job.transitions].reverse().map((transition, index) => (
                <li key={`${transition.at}-${index}`} className="timeline__item">
                  <span className={`timeline__dot ${stateTone(transition.to)}`} aria-hidden />
                  <div className="timeline__body">
                    <div className="timeline__head">
                      <strong>{transition.message}</strong>
                      <span className="mono">{formatDateTime(transition.at, lang)}</span>
                    </div>
                    <p className="timeline__meta">
                      <Chip tone="quiet">{transition.reasonCode}</Chip>
                      <span>{transition.actor}</span>
                      {transition.creditEffect && <span className="mono">{transition.creditEffect}</span>}
                    </p>
                  </div>
                </li>
              ))}
            </ol>
          </Panel>

          <Panel title={t("jobs.detail.attempts")}>
            {job.attempts.length === 0 ? (
              <EmptyState>{t("jobs.detail.noAttempts")}</EmptyState>
            ) : (
              <div className="attempt-list">
                {job.attempts.map((attempt) => (
                  <div className="attempt" key={attempt.id}>
                    <div className="attempt__head">
                      <strong>{t("jobs.detail.attempt", { n: attempt.number })}</strong>
                      <Chip tone={attempt.state === "SUCCEEDED" ? "live" : attempt.state === "FAILED" || attempt.state === "LOST" ? "bad" : "warm"}>
                        {attempt.state}
                      </Chip>
                    </div>
                    <div className="attempt__facts">
                      <span><em>{t("common.gpu")}</em> {attempt.gpu}</span>
                      <span><em>{t("jobs.detail.credits")}</em> {formatCredits(attempt.credits, lang)}</span>
                      <span><em>{t("common.runtime")}</em> {formatMinutes(attempt.plannedMinutes, lang)}</span>
                      <span><em>{t("jobs.detail.exit")}</em> {attempt.exitReason ?? "—"}</span>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </Panel>

          <Panel title={t("jobs.detail.config")}>
            <dl className="definition">
              <div><dt>{t("common.command")}</dt><dd className="mono">{job.execution.command}</dd></div>
              <div><dt>{t("common.output")}</dt><dd className="mono">{job.execution.outputDirectory || "—"}</dd></div>
              <div><dt>{t("common.runtime")}</dt><dd>{formatMinutes(job.execution.maxRuntimeMinutes, lang)}</dd></div>
              <div><dt>{t("jobs.detail.checkpoint")}</dt><dd>{job.execution.checkpointIntervalMinutes} {t("common.minutes")}</dd></div>
              <div><dt>{t("jobs.detail.gpus")}</dt><dd>{job.resource.gpuPreference.join(" → ")}</dd></div>
              <div><dt>{t("jobs.detail.deadline")}</dt><dd>{job.scheduling.deadline ? formatDateTime(job.scheduling.deadline, lang) : "—"}</dd></div>
            </dl>
          </Panel>
        </div>

        <aside className="detail-grid__side">
          <Panel title={t("jobs.detail.billing")} tone="accent">
            <div className="stat-row">
              <Stat label={t("jobs.detail.hold")} value={formatCredits(job.holdCredits, lang)} unit={t("common.credits")} tone="copper" />
              <Stat label={t("jobs.detail.spent")} value={formatCredits(job.spentCredits, lang)} unit={t("common.credits")} />
            </div>
            <Meter
              value={job.budget.maxCredits > 0 ? job.spentCredits / job.budget.maxCredits : 0}
              label={t("jobs.detail.max")}
              hint={`${formatCredits(job.spentCredits, lang)} / ${formatCredits(job.budget.maxCredits, lang)}`}
              tone={job.budget.maxCredits > 0 && job.spentCredits / job.budget.maxCredits > 0.8 ? "amber" : "copper"}
            />
            <p className="panel__aside">
              {t("submit.warning")} {Math.round(job.budget.warningThreshold * 100)}% ·{" "}
              {job.budget.autoStopAtLimit ? t("jobs.detail.autoStop") : "—"}
            </p>
          </Panel>

          {job.priority && (
            <Panel title={t("queue.why")}>
              <div className="priority-summary">
                <span className="priority-summary__total">{job.priority.total.toFixed(1)}</span>
                <span className="muted">{job.pendingReason?.message}</span>
              </div>
              <Meter value={job.priority.age / 100} label={t("queue.breakdown.age")} />
              <Meter value={job.priority.fairShare / 100} label={t("queue.breakdown.fair")} />
              <Meter value={job.priority.qos / 100} label={t("queue.breakdown.qos")} />
              <Meter value={job.priority.capabilityFit / 100} label={t("queue.breakdown.fit")} />
            </Panel>
          )}

          <Panel title={t("jobs.detail.candidates")} subtitle={t("submit.quoteHint")}>
            <div className="candidate-list">
              {job.candidateEstimates.map((estimate) => (
                <div className="candidate" key={estimate.gpu}>
                  <span className="candidate__gpu">{estimate.gpu}</span>
                  <span>{formatMinutes(estimate.runtimeMinutes, lang)}</span>
                  <span className="mono">{formatCredits(estimate.lowCredits, lang)}–{formatCredits(estimate.highCredits, lang)}</span>
                  {estimate.recommended && <Chip tone="copper">{t("submit.recommended")}</Chip>}
                </div>
              ))}
            </div>
            {job.estimate.assumptions && job.estimate.assumptions.length > 0 && (
              <ul className="assumptions">
                {job.estimate.assumptions.map((assumption, index) => (
                  <li key={index}>{lang === "en" ? assumption.en : assumption.zh}</li>
                ))}
              </ul>
            )}
          </Panel>

          <Panel title={t("common.actions")}>
            <div className="action-stack">
              {canCheckpoint && (
                <Button onClick={() => act("checkpoint")} loading={busy === "checkpoint"}>
                  {t("queue.checkpoint")}
                </Button>
              )}
              {canPreempt && (
                <Button onClick={() => act("preempt")} loading={busy === "preempt"}>
                  {t("queue.preempt")}
                </Button>
              )}
              {canAdjust && (
                <>
                  <Button onClick={() => act("expand-gpu")} loading={busy === "expand-gpu"}>
                    {t("queue.expand")}
                  </Button>
                  <Button onClick={() => act("enable-fallback")} loading={busy === "enable-fallback"}>
                    {t("queue.fallback")}
                  </Button>
                </>
              )}
              {!finished && (
                <Button variant="danger" onClick={() => act("cancel")} loading={busy === "cancel"}>
                  {t("queue.cancel")}
                </Button>
              )}
              {finished && (
                <Button variant="primary" onClick={() => act("retry")} loading={busy === "retry"}>
                  {t("queue.retry")}
                </Button>
              )}
              <Link to="/jobs" navigate={navigate} className="text-link action-stack__link">
                {t("jobs.detail.back")}
              </Link>
            </div>
          </Panel>

          {job.session && (
            <Panel title={t("common.sessions")}>
              <dl className="definition definition--tight">
                <div><dt>{t("common.gpu")}</dt><dd>{job.session.gpu}</dd></div>
                <div><dt>{t("common.state")}</dt><dd>{job.session.state}</dd></div>
                <div><dt>{t("common.region")}</dt><dd>{job.session.region ?? "—"}</dd></div>
                <div><dt>{t("common.deadline")}</dt><dd>{formatDateTime(job.session.leaseExpiresAt, lang)}</dd></div>
              </dl>
            </Panel>
          )}
        </aside>
      </div>
      <p className="page-footnote">{ACTIVE.includes(job.state) ? job.stateMessage : job.stateMessage}</p>
    </div>
  );
}
