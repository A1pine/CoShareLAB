import { useEffect, useMemo, useReducer, useState, type ReactNode } from "react";
import { ApiError, api, type Quote } from "../api";
import { useAuth } from "../auth";
import { Button, Chip, EmptyState, ErrorState, LoadingState, PageHeader, Panel } from "../components";
import { formatCredits, formatMinutes, formatPercent } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";
import {
  buildPayload,
  draftReducer,
  emptyDraft,
  QOS_LIMITS,
  validateDraft,
  type Draft,
} from "../submitDraft";

const QOS = ["interactive", "standard", "batch", "opportunistic"];

export function Submit({ projectId, navigate }: { projectId: string; navigate: (to: string) => void }) {
  const { t, lang } = useI18n();
  const { user } = useAuth();
  const templatesState = usePolling(api.templates, [lang], 30000);
  const gpusState = usePolling(api.gpus, [lang], 8000);
  const [draft, dispatch] = useReducer(draftReducer, emptyDraft);
  const [step, setStep] = useState(0);
  const [search, setSearch] = useState("");
  const [quote, setQuote] = useState<Quote | null>(null);
  const [quoting, setQuoting] = useState(false);
  const [quoteError, setQuoteError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<{ message: string; action?: string } | null>(null);

  const templates = templatesState.data?.templates ?? [];
  const gpus = gpusState.data?.gpus ?? [];
  const selectedTemplate = useMemo(
    () => templates.find((template) => template.id === draft.templateId),
    [templates, draft.templateId],
  );

  const filteredTemplates = useMemo(() => {
    const query = search.trim().toLowerCase();
    if (!query) return templates;
    return templates.filter((template) =>
      [template.name, template.summary, template.category, ...template.inputFormats]
        .join(" ")
        .toLowerCase()
        .includes(query),
    );
  }, [templates, search]);

  const payload = useMemo(
    () => buildPayload(draft, projectId, selectedTemplate, user?.username ?? ""),
    [draft, projectId, selectedTemplate, user?.username],
  );
  const signature = JSON.stringify(payload);

  useEffect(() => {
    if (step !== 2 || !selectedTemplate) return;
    let alive = true;
    setQuote(null);
    setQuoting(true);
    setQuoteError(null);
    const timer = window.setTimeout(async () => {
      try {
        const next = await api.quote(payload);
        if (alive) setQuote(next);
      } catch (cause) {
        if (alive) setQuoteError(cause instanceof Error ? cause.message : String(cause));
      } finally {
        if (alive) setQuoting(false);
      }
    }, 220);
    return () => {
      alive = false;
      window.clearTimeout(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step, signature, lang, selectedTemplate?.id]);

  const submit = async () => {
    setSubmitting(true);
    setSubmitError(null);
    try {
      const job = await api.submit(payload);
      navigate(`/jobs/${job.id}`);
    } catch (cause) {
      if (cause instanceof ApiError) {
        setSubmitError({ message: cause.message, action: cause.action });
      } else {
        setSubmitError({ message: cause instanceof Error ? cause.message : String(cause) });
      }
    } finally {
      setSubmitting(false);
    }
  };

  if (templatesState.error && !templatesState.data) {
    return <div className="page"><ErrorState message={templatesState.error} onRetry={templatesState.reload} /></div>;
  }
  if (!templatesState.data) return <div className="page"><LoadingState /></div>;

  const problems = validateDraft(draft);

  return (
    <div className="page">
      <PageHeader kicker={t("submit.subtitle")} title={t("submit.title")} subtitle={t("submit.stepOf", { n: step + 1 })} />

      <div className="steps" aria-label={t("submit.title")}>
        {[0, 1, 2].map((index) => (
          <div key={index} className={`steps__item ${step === index ? "is-active" : ""} ${step > index ? "is-done" : ""}`}>
            <span className="steps__index">{index + 1}</span>
            <span>{t(["submit.step.source", "submit.step.resources", "submit.step.review"][index])}</span>
          </div>
        ))}
      </div>

      {step === 0 && (
        <Panel title={t("submit.chooseTemplate")} subtitle={t("submit.step.source")}>
          <div className="template-search">
            <input
              className="input"
              type="search"
              value={search}
              placeholder={t("submit.search")}
              onChange={(event) => setSearch(event.target.value)}
              aria-label={t("submit.search")}
            />
          </div>
          {filteredTemplates.length === 0 ? (
            <EmptyState>{t("submit.searchEmpty")}</EmptyState>
          ) : (
            <div className="template-grid template-grid--select">
              {filteredTemplates.map((template) => (
                <button
                  type="button"
                  key={template.id}
                  className={`template-card template-card--button ${draft.templateId === template.id ? "is-selected" : ""}`}
                  onClick={() => {
                    dispatch({ type: "template", template });
                    setStep(1);
                  }}
                >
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
                </button>
              ))}
            </div>
          )}
        </Panel>
      )}

      {step === 1 && selectedTemplate && (
        <div className="submit-grid">
          <Panel title={t("submit.step.resources")} subtitle={selectedTemplate.name}>
            <div className="field">
              <span className="field__label">{t("submit.gpu")}</span>
              <p className="field__hint">{t("submit.gpuHint")}</p>
              <div className="gpu-picker">
                {(gpus.length > 0 ? gpus : selectedTemplate.defaultGpus.map((model) => ({ model, label: model, vramGb: 0, stock: 0, ratePerMinute: 0, successRate: 0, positioning: "", scenarios: [], speedFactor: 1, waitLowMinutes: 0, waitHighMinutes: 0, defaultFallback: false }))).map((gpu) => {
                  const order = draft.gpus.indexOf(gpu.model);
                  return (
                    <label key={gpu.model} className={`gpu-option ${order >= 0 ? "is-selected" : ""}`}>
                      <input type="checkbox" checked={order >= 0} onChange={() => dispatch({ type: "gpu", gpu: gpu.model })} />
                      <span className="gpu-option__name">{gpu.label}</span>
                      <span className="gpu-option__meta">
                        {gpu.vramGb > 0 ? `${gpu.vramGb} GB · ${formatCredits(gpu.ratePerMinute, lang)}/min` : gpu.model}
                      </span>
                      {order >= 0 && <span className="gpu-option__order">{order + 1}</span>}
                    </label>
                  );
                })}
              </div>
            </div>

            <div className="form-grid">
              <Field label={t("submit.minVramLabel")}>
                <input
                  className="input"
                  type="number"
                  min={1}
                  max={80}
                  value={draft.minVram}
                  onChange={(event) => dispatch({ type: "field", field: "minVram", value: Number(event.target.value) })}
                />
              </Field>
              <Field label={t("submit.maxRuntime")} hint={`${t("common.max")} ${QOS_LIMITS[draft.qos] ?? 180}`}>
                <input
                  className="input"
                  type="number"
                  min={1}
                  max={QOS_LIMITS[draft.qos] ?? 180}
                  value={draft.maxRuntime}
                  onChange={(event) => dispatch({ type: "field", field: "maxRuntime", value: Number(event.target.value) })}
                />
              </Field>
              <Field label={t("submit.maxWait")}>
                <input
                  className="input"
                  type="number"
                  min={1}
                  value={draft.maxWait}
                  onChange={(event) => dispatch({ type: "field", field: "maxWait", value: Number(event.target.value) })}
                />
              </Field>
              <Field label={t("submit.qos")} hint={t("submit.qosHint")}>
                <select
                  className="select"
                  value={draft.qos}
                  onChange={(event) => dispatch({ type: "qos", qos: event.target.value })}
                >
                  {QOS.map((qos) => (
                    <option key={qos} value={qos}>{t(`qos.${qos}`)}</option>
                  ))}
                </select>
              </Field>
              <Field label={t("submit.budget")} hint={t("submit.budgetHint")}>
                <input
                  className="input"
                  type="number"
                  min={0.1}
                  step={0.5}
                  value={draft.budget}
                  onChange={(event) => dispatch({ type: "field", field: "budget", value: Number(event.target.value) })}
                />
              </Field>
              <Field label={t("submit.warningPercent")}>
                <input
                  className="input"
                  type="number"
                  min={10}
                  max={95}
                  step={5}
                  value={Math.round(draft.warning * 100)}
                  onChange={(event) => dispatch({ type: "field", field: "warning", value: Number(event.target.value) / 100 })}
                />
              </Field>
              <Field label={t("submit.deadline")} hint={t("submit.deadlineOptional")}>
                <input
                  className="input"
                  type="datetime-local"
                  value={draft.deadline}
                  onChange={(event) => dispatch({ type: "field", field: "deadline", value: event.target.value })}
                />
              </Field>
              <Field label={t("submit.name")}>
                <input
                  className="input"
                  value={draft.name}
                  placeholder={t("submit.namePlaceholder")}
                  onChange={(event) => dispatch({ type: "field", field: "name", value: event.target.value })}
                />
              </Field>
            </div>

            <div className="toggle-row">
              <Toggle
                checked={draft.fallback}
                onChange={(value) => dispatch({ type: "field", field: "fallback", value })}
                label={t("submit.fallback")}
              />
              <Toggle
                checked={draft.preemption}
                onChange={(value) => dispatch({ type: "field", field: "preemption", value })}
                label={t("submit.preemption")}
                hint={t("submit.preemptHint")}
              />
              <Toggle
                checked={draft.migration}
                onChange={(value) => dispatch({ type: "field", field: "migration", value })}
                label={t("submit.migration")}
              />
            </div>

            <details className="disclosure">
              <summary>{t("submit.step.resources")} · {t("submit.command")}</summary>
              <div className="form-grid">
                <Field label={t("submit.command")}>
                  <input
                    className="input mono"
                    value={draft.command}
                    onChange={(event) => dispatch({ type: "field", field: "command", value: event.target.value })}
                  />
                </Field>
                <Field label={t("submit.smoke")}>
                  <input
                    className="input mono"
                    value={draft.smoke}
                    onChange={(event) => dispatch({ type: "field", field: "smoke", value: event.target.value })}
                  />
                </Field>
                <Field label={t("submit.output")}>
                  <input
                    className="input mono"
                    value={draft.output}
                    onChange={(event) => dispatch({ type: "field", field: "output", value: event.target.value })}
                  />
                </Field>
              </div>
              <Field label={t("submit.inputs")} hint={t("submit.inputsHint")}>
                <textarea
                  className="input input--area mono"
                  rows={3}
                  value={draft.inputsText}
                  placeholder={t("submit.inputsPlaceholder")}
                  onChange={(event) => dispatch({ type: "field", field: "inputsText", value: event.target.value })}
                />
              </Field>
            </details>

            <div className="form-actions">
              <Button onClick={() => setStep(0)}>{t("submit.backStep")}</Button>
              <Button
                variant="primary"
                disabled={problems.includes("gpus") || problems.includes("budget") || problems.includes("runtime")}
                onClick={() => setStep(2)}
              >
                {t("submit.continue")}
              </Button>
            </div>
          </Panel>

          <aside className="submit-grid__side">
            <Panel title={selectedTemplate.name} subtitle={selectedTemplate.summary}>
              <dl className="definition definition--tight">
                <div><dt>{t("submit.minVram")}</dt><dd>{selectedTemplate.minVramGb} GB</dd></div>
                <div><dt>{t("submit.checkpoint")}</dt><dd>{selectedTemplate.checkpointMinutes} min</dd></div>
                <div><dt>{t("submit.deploy")}</dt><dd>{formatMinutes(selectedTemplate.deployMinutes, lang)}</dd></div>
                <div><dt>{t("submit.defaults")}</dt><dd>{selectedTemplate.defaultGpus.join(" · ")}</dd></div>
              </dl>
              <p className="panel__aside">{selectedTemplate.checkpointHint}</p>
              <p className="panel__aside">{selectedTemplate.outputHint}</p>
            </Panel>
          </aside>
        </div>
      )}

      {step === 2 && selectedTemplate && (
        <div className="submit-grid">
          <Panel title={t("submit.quote")} subtitle={t("submit.quoteHint")}>
            {quoting && <p className="panel__aside">{t("submit.quoteLoading")}</p>}
            {quoteError && <p className="inline-error" role="alert">{t("submit.quoteError")}: {quoteError}</p>}
            {quote && (
              <>
                <table className="data-table quote-table">
                  <thead>
                    <tr>
                      <th>{t("common.gpu")}</th>
                      <th>{t("common.wait")}</th>
                      <th>{t("common.runtime")}</th>
                      <th className="is-numeric">{t("common.credits")}</th>
                      <th className="is-numeric">{t("common.success")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {quote.estimates.map((estimate) => (
                      <tr key={estimate.gpu} className={estimate.recommended ? "is-recommended" : ""}>
                        <td>
                          <span className="table-title">{estimate.gpu}</span>
                          {estimate.recommended && <Chip tone="copper">{t("submit.recommended")}</Chip>}
                          {!estimate.fitsVram && <Chip tone="bad">VRAM</Chip>}
                        </td>
                        <td>{estimate.waitLowMinutes}–{estimate.waitHighMinutes} min</td>
                        <td>{formatMinutes(estimate.runtimeMinutes, lang)}</td>
                        <td className="is-numeric mono">
                          {formatCredits(estimate.lowCredits, lang)}–{formatCredits(estimate.highCredits, lang)}
                        </td>
                        <td className="is-numeric">{formatPercent(estimate.successRate, lang)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                {quote.warnings && quote.warnings.length > 0 && (
                  <ul className="warnings">
                    {quote.warnings.map((warning, index) => <li key={index}>{warning}</li>)}
                  </ul>
                )}
                <div className="quote-foot">
                  <div>
                    <span className="quote-foot__label">{t("submit.hold")}</span>
                    <strong className="quote-foot__value">{formatCredits(quote.requestedHold, lang)} {t("common.credits")}</strong>
                  </div>
                  <p>{t("submit.reviewNote")}</p>
                </div>
              </>
            )}

            {submitError && (
              <div className="inline-error" role="alert">
                <strong>{t("submit.error")}</strong>
                <p>{submitError.message}</p>
                {submitError.action && <p>{submitError.action}</p>}
              </div>
            )}

            <div className="form-actions">
              <Button onClick={() => setStep(1)}>{t("submit.backStep")}</Button>
              <Button variant="primary" onClick={submit} loading={submitting} disabled={!quote || quoting}>
                {t("submit.action")}
              </Button>
            </div>
          </Panel>

          <aside className="submit-grid__side">
            <Panel title={selectedTemplate.name} subtitle={t("submit.step.review")}>
              <dl className="definition definition--tight">
                <div><dt>{t("common.gpu")}</dt><dd>{draft.gpus.join(" → ") || t("common.none")}</dd></div>
                <div><dt>{t("common.qos")}</dt><dd>{t(`qos.${draft.qos}`)}</dd></div>
                <div><dt>{t("submit.maxRuntime")}</dt><dd>{formatMinutes(draft.maxRuntime, lang)}</dd></div>
                <div><dt>{t("submit.budget")}</dt><dd className="mono">{formatCredits(draft.budget, lang)}</dd></div>
                <div><dt>{t("submit.minVram")}</dt><dd>{draft.minVram} GB</dd></div>
                <div><dt>{t("common.deadline")}</dt><dd>{draft.deadline ? new Date(draft.deadline).toLocaleString() : "—"}</dd></div>
              </dl>
              {quote?.recommended && (
                <p className="panel__aside">
                  {t("submit.recommended")}: {quote.recommended.gpu} · {formatCredits(quote.recommended.totalCredits, lang)} {t("common.credits")}
                </p>
              )}
            </Panel>
          </aside>
        </div>
      )}
    </div>
  );
}

function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    <label className="field">
      <span className="field__label">{label}</span>
      {children}
      {hint && <span className="field__hint">{hint}</span>}
    </label>
  );
}

function Toggle({
  checked,
  onChange,
  label,
  hint,
}: {
  checked: boolean;
  onChange: (value: boolean) => void;
  label: string;
  hint?: string;
}) {
  return (
    <label className="toggle">
      <input type="checkbox" checked={checked} onChange={(event) => onChange(event.target.checked)} />
      <span className="toggle__track" aria-hidden />
      <span className="toggle__text">
        <span>{label}</span>
        {hint && <small>{hint}</small>}
      </span>
    </label>
  );
}

// Re-exported for tests that prefer the template shape without importing api.
export type { Draft };
