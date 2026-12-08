import { useState } from "react";
import { api, type QueueItem } from "../api";
import {
  Button,
  Chip,
  EmptyState,
  ErrorState,
  LoadingState,
  PageHeader,
  Panel,
  PriorityBars,
  ReasonBlock,
} from "../components";
import { formatCredits, formatDateTime, stateTone } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";
import { Link } from "../router";

export function Queue({ projectId, navigate }: { projectId: string; navigate: (to: string) => void }) {
  const { t, lang } = useI18n();
  const state = usePolling(api.queue, [lang], 2200);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const items = (state.data?.queue ?? []).filter((item) => item.projectId === projectId);

  const act = async (jobId: string, action: "expand-gpu" | "enable-fallback" | "cancel" | "retry") => {
    setBusy(jobId);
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

  if (state.error && !state.data) return <div className="page"><ErrorState message={state.error} onRetry={state.reload} /></div>;
  if (!state.data) return <div className="page"><LoadingState /></div>;

  return (
    <div className="page">
      <PageHeader
        kicker={`${items.length} ${t("nav.queue")}`}
        title={t("queue.title")}
        subtitle={t("queue.subtitle")}
        action={<Button variant="primary" onClick={() => navigate("/submit")}>{t("nav.submit")}</Button>}
      />

      {error && <p className="inline-error" role="alert">{t("errors.action", { message: error })}</p>}

      {items.length === 0 ? (
        <Panel>
          <EmptyState>{t("queue.empty")}</EmptyState>
        </Panel>
      ) : (
        <div className="queue-cards">
          {items.map((item) => (
            <QueueCard
              key={item.jobId}
              item={item}
              busy={busy === item.jobId}
              onAction={(action) => act(item.jobId, action)}
              navigate={navigate}
            />
          ))}
        </div>
      )}
      <p className="page-footnote">{t("queue.actionsHint")}</p>
    </div>
  );
}

function QueueCard({
  item,
  busy,
  onAction,
  navigate,
}: {
  item: QueueItem;
  busy: boolean;
  onAction: (action: "expand-gpu" | "enable-fallback" | "cancel") => void;
  navigate: (to: string) => void;
}) {
  const { t, lang } = useI18n();
  return (
    <article className="queue-card">
      <div className="queue-card__rank">
        <span className="queue-card__number">{String(item.position).padStart(2, "0")}</span>
        <span className="queue-card__position">{t("queue.position", { n: item.position })}</span>
      </div>

      <div className="queue-card__main">
        <div className="queue-card__head">
          <div>
            <Link to={`/jobs/${item.jobId}`} navigate={navigate} className="queue-card__title">
              {item.displayName}
            </Link>
            <p className="queue-card__meta">
              {item.submittedBy} · {t(`qos.${item.qos}`)} · {formatDateTime(item.createdAt, lang)}
            </p>
          </div>
          <div className="queue-card__badges">
            <Chip tone={stateTone(item.state)} dot>{item.stateMessage}</Chip>
            <Chip tone="copper">{t("common.priority")} {item.priority.total.toFixed(1)}</Chip>
          </div>
        </div>

        <ReasonBlock reason={item.pendingReason} />

        <div className="queue-card__facts">
          <span><em>{t("common.gpu")}</em> {item.candidates.join(" → ") || "—"}</span>
          <span><em>{t("common.wait")}</em> {t("queue.wait", { low: item.waitLowMinutes, high: item.waitHighMinutes })}</span>
          <span><em>{t("common.estimate")}</em> {t("queue.estimate", { n: formatCredits(item.estimatedCredits, lang) })}</span>
          <span><em>{t("common.hold")}</em> {formatCredits(item.holdCredits, lang)}</span>
          <span><em>{t("common.runtime")}</em> {item.maxRuntimeMinutes} {t("common.minutes")}</span>
        </div>

        <details className="disclosure">
          <summary>{t("queue.why")}</summary>
          <PriorityBars priority={item.priority} />
        </details>
      </div>

      <div className="queue-card__actions">
        <Button size="sm" onClick={() => onAction("expand-gpu")} disabled={busy}>
          {t("queue.expand")}
        </Button>
        <Button size="sm" onClick={() => onAction("enable-fallback")} disabled={busy}>
          {t("queue.fallback")}
        </Button>
        <Button size="sm" variant="danger" onClick={() => onAction("cancel")} disabled={busy}>
          {t("queue.cancel")}
        </Button>
      </div>
    </article>
  );
}
