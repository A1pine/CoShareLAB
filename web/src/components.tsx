import type { ReactNode } from "react";
import { classNames } from "./format";
import { useI18n } from "./i18n";
import type { Priority, ReasonView } from "./api";

export function Panel({
  title,
  subtitle,
  action,
  children,
  className,
  tone,
}: {
  title?: string;
  subtitle?: string;
  action?: ReactNode;
  children: ReactNode;
  className?: string;
  tone?: "plain" | "accent";
}) {
  return (
    <section className={classNames("panel", tone === "accent" && "panel--accent", className)}>
      {(title || action) && (
        <header className="panel__head">
          <div>
            {title && <h2 className="panel__title">{title}</h2>}
            {subtitle && <p className="panel__subtitle">{subtitle}</p>}
          </div>
          {action}
        </header>
      )}
      {children}
    </section>
  );
}

export function Button({
  children,
  onClick,
  variant = "ghost",
  size = "md",
  type = "button",
  disabled,
  loading,
  title,
}: {
  children: ReactNode;
  onClick?: () => void;
  variant?: "primary" | "ghost" | "danger" | "quiet";
  size?: "md" | "sm";
  type?: "button" | "submit";
  disabled?: boolean;
  loading?: boolean;
  title?: string;
}) {
  return (
    <button
      type={type}
      className={classNames("button", `button--${variant}`, size === "sm" && "button--sm")}
      onClick={onClick}
      disabled={disabled || loading}
      title={title}
      aria-busy={loading || undefined}
    >
      {loading ? <span className="button__spinner" aria-hidden /> : null}
      {children}
    </button>
  );
}

export function Chip({
  children,
  tone = "neutral",
  dot,
}: {
  children: ReactNode;
  tone?: "neutral" | "live" | "warm" | "bad" | "quiet" | "copper";
  dot?: boolean;
}) {
  return (
    <span className={classNames("chip", `chip--${tone}`)}>
      {dot && <span className="chip__dot" aria-hidden />}
      {children}
    </span>
  );
}

export function Meter({
  value,
  label,
  hint,
  tone = "ink",
}: {
  value: number;
  label?: string;
  hint?: string;
  tone?: "ink" | "copper" | "green" | "amber";
}) {
  const percent = Math.max(0, Math.min(1, value));
  return (
    <div className="meter">
      {(label || hint) && (
        <div className="meter__labels">
          <span>{label}</span>
          <span className="meter__hint">{hint}</span>
        </div>
      )}
      <div
        className={classNames("meter__track", `meter__track--${tone}`)}
        role="progressbar"
        aria-valuenow={Math.round(percent * 100)}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-label={label}
      >
        <span className="meter__fill" style={{ width: `${percent * 100}%` }} />
      </div>
    </div>
  );
}

export function PriorityBars({ priority }: { priority: Priority }) {
  const { t } = useI18n();
  const rows: { key: string; value: number; negative?: boolean }[] = [
    { key: "queue.breakdown.age", value: priority.age },
    { key: "queue.breakdown.fair", value: priority.fairShare },
    { key: "queue.breakdown.qos", value: priority.qos },
    { key: "queue.breakdown.deadline", value: priority.deadlineUrgency },
    { key: "queue.breakdown.fit", value: priority.capabilityFit },
    { key: "queue.breakdown.backfill", value: priority.backfillFit },
    { key: "queue.breakdown.penalty", value: priority.sizePenalty, negative: true },
  ];
  return (
    <div className="priority-bars">
      {rows.map((row) => (
        <div className="priority-bars__row" key={row.key}>
          <span className="priority-bars__label">{t(row.key)}</span>
          <span className="priority-bars__track">
            <span
              className={classNames("priority-bars__fill", row.negative && "is-negative")}
              style={{ width: `${Math.min(100, Math.abs(row.value))}%` }}
            />
          </span>
          <span className="priority-bars__value">
            {row.negative ? "−" : ""}
            {row.value.toFixed(1)}
          </span>
        </div>
      ))}
      <div className="priority-bars__total">
        <span>{t("common.priority")}</span>
        <strong>{priority.total.toFixed(1)}</strong>
      </div>
    </div>
  );
}

export function ReasonBlock({ reason }: { reason: ReasonView }) {
  return (
    <div className="reason">
      <p className="reason__message">{reason.message}</p>
      {reason.action && <p className="reason__action">{reason.action}</p>}
    </div>
  );
}

export function EmptyState({ children }: { children: ReactNode }) {
  return <div className="empty">{children}</div>;
}

export function LoadingState({ label }: { label?: string }) {
  const { t } = useI18n();
  return (
    <div className="loading" aria-live="polite">
      <span className="loading__pulse" aria-hidden />
      {label ?? t("common.loading")}
    </div>
  );
}

export function ErrorState({ message, onRetry }: { message: string; onRetry?: () => void }) {
  const { t } = useI18n();
  return (
    <div className="error-panel" role="alert">
      <p>{t("errors.load", { message })}</p>
      {onRetry && <Button onClick={onRetry}>{t("common.retry")}</Button>}
    </div>
  );
}

export function PageHeader({
  kicker,
  title,
  subtitle,
  action,
}: {
  kicker?: string;
  title: string;
  subtitle?: string;
  action?: ReactNode;
}) {
  return (
    <header className="page-head">
      <div>
        {kicker && <p className="page-head__kicker">{kicker}</p>}
        <h1 className="page-head__title">{title}</h1>
        {subtitle && <p className="page-head__subtitle">{subtitle}</p>}
      </div>
      {action}
    </header>
  );
}

export function Stat({
  label,
  value,
  unit,
  tone,
}: {
  label: string;
  value: ReactNode;
  unit?: string;
  tone?: "copper" | "green";
}) {
  return (
    <div className={classNames("stat", tone && `stat--${tone}`)}>
      <span className="stat__label">{label}</span>
      <span className="stat__value">
        {value}
        {unit && <span className="stat__unit">{unit}</span>}
      </span>
    </div>
  );
}
