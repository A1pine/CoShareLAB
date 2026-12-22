import { api } from "../api";
import { useAuth } from "../auth";
import { EmptyState, ErrorState, LoadingState, PageHeader, Panel } from "../components";
import { formatCredits, formatPercent } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";

export function Resources() {
  const { t, lang } = useI18n();
  const { user } = useAuth();
  const isAdmin = user?.role === "admin";
  const gpus = usePolling(api.gpus, [lang], 5000);
  const admin = usePolling(() => (isAdmin ? api.admin() : Promise.resolve(null)), [lang, isAdmin], 5000);
  const templates = usePolling(api.templates, [lang], 30000);

  if (gpus.error && !gpus.data) return <div className="page"><ErrorState message={gpus.error} onRetry={gpus.reload} /></div>;
  if (!gpus.data) return <div className="page"><LoadingState /></div>;

  const accounts = admin.data?.inventory.accounts ?? [];
  const catalog = templates.data?.templates ?? [];

  return (
    <div className="page">
      <PageHeader kicker={t("resources.subtitle")} title={t("resources.title")} subtitle={t("resources.agents")} />

      <section className="gpu-grid">
        {gpus.data.gpus.map((gpu) => (
          <article className="gpu-card" key={gpu.model}>
            <header className="gpu-card__head">
              <div>
                <h2>{gpu.label}</h2>
                <p>{gpu.positioning}</p>
              </div>
              <span className="gpu-card__stock">
                {Array.from({ length: Math.max(1, Math.min(gpu.stock + 1, 6)) }).map((_, index) => (
                  <span key={index} className={`inventory__dot ${index < gpu.stock ? "is-free" : "is-busy"}`} />
                ))}
                <span className="mono">{gpu.stock}</span>
              </span>
            </header>
            <dl className="gpu-card__spec">
              <div><dt>{t("submit.minVram")}</dt><dd>{gpu.vramGb} GB</dd></div>
              <div><dt>{t("resources.rate")}</dt><dd className="mono">{formatCredits(gpu.ratePerMinute, lang)}{t("common.perMinute")}</dd></div>
              <div><dt>{t("common.success")}</dt><dd>{formatPercent(gpu.successRate, lang)}</dd></div>
              <div><dt>{t("common.wait")}</dt><dd>{gpu.waitLowMinutes}–{gpu.waitHighMinutes} min</dd></div>
            </dl>
            <p className="gpu-card__scenarios">{gpu.scenarios.join(" · ")}</p>
          </article>
        ))}
      </section>

      {isAdmin && (
        <Panel title={t("resources.accounts")} subtitle={t("resources.agents")} className="table-panel">
          {accounts.length === 0 ? (
            <EmptyState>{t("common.empty")}</EmptyState>
          ) : (
            <table className="data-table">
            <thead>
              <tr>
                <th>{t("resources.accounts")}</th>
                <th>{t("common.region")}</th>
                <th className="is-numeric">{t("resources.accountCredits")}</th>
                <th className="is-numeric">{t("common.sessions")}</th>
                <th>{t("common.eligible")}</th>
              </tr>
            </thead>
            <tbody>
              {accounts.map((account) => (
                <tr key={account.id}>
                  <td>
                    <span className="table-title">{account.label}</span>
                    <span className="table-meta mono">{account.id}</span>
                  </td>
                  <td>{account.region || "—"}</td>
                  <td className="is-numeric mono">{formatCredits(account.credits, lang)}</td>
                  <td className="is-numeric mono">{account.activeSessions}</td>
                  <td>{account.eligible.join(" · ")}</td>
                </tr>
              ))}
            </tbody>
            </table>
          )}
        </Panel>
      )}

      <Panel title={t("resources.templates")}>
        {catalog.length === 0 ? (
          <EmptyState>{t("common.empty")}</EmptyState>
        ) : (
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("projects.templates")}</th>
                <th>{t("submit.minVram")}</th>
                <th>{t("submit.defaults")}</th>
                <th>{t("submit.deploy")}</th>
                <th>{t("submit.checkpoint")}</th>
              </tr>
            </thead>
            <tbody>
              {catalog.map((template) => (
                <tr key={template.id}>
                  <td>
                    <span className="table-title">{template.name}</span>
                    <span className="table-meta">{template.category} · {template.summary}</span>
                  </td>
                  <td>{template.minVramGb} GB</td>
                  <td>{template.defaultGpus.join(" / ")}</td>
                  <td className="mono">{template.deployMinutes} min</td>
                  <td>{template.checkpointMinutes} min</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Panel>
    </div>
  );
}
