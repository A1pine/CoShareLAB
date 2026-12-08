import { api } from "../api";
import { Chip, EmptyState, ErrorState, LoadingState, PageHeader, Panel, Stat } from "../components";
import { formatCredits, formatDateTime } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";

export function Admin() {
  const { t, lang } = useI18n();
  const state = usePolling(api.admin, [lang], 3000);

  if (state.error && !state.data) return <div className="page"><ErrorState message={state.error} onRetry={state.reload} /></div>;
  if (!state.data) return <div className="page"><LoadingState /></div>;

  const { inventory, sessions, stats, connected } = state.data;

  return (
    <div className="page">
      <PageHeader
        kicker={t("admin.subtitle")}
        title={t("admin.title")}
        subtitle={t("admin.orphanHint")}
        action={<Chip tone={connected ? "live" : "bad"} dot>{connected ? t("admin.connected") : t("header.offline")}</Chip>}
      />

      <section className="wallet-strip">
        <Stat label={t("admin.stats.total")} value={stats.total} />
        <Stat label={t("admin.stats.active")} value={stats.active} tone="green" />
        <Stat label={t("admin.stats.events")} value={stats.events} />
        <Stat label={t("resources.accounts")} value={inventory.accounts.length} />
        <Stat label={t("common.sessions")} value={sessions.length} tone="copper" />
      </section>

      <Panel title={t("admin.sessions")} subtitle={t("admin.orphanHint")} className="table-panel">
        {sessions.length === 0 ? (
          <EmptyState>{t("admin.sessionsEmpty")}</EmptyState>
        ) : (
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("common.sessions")}</th>
                <th>{t("resources.accounts")}</th>
                <th>{t("common.gpu")}</th>
                <th>{t("common.state")}</th>
                <th>{t("common.deadline")}</th>
                <th>{t("common.job")}</th>
              </tr>
            </thead>
            <tbody>
              {sessions.map((session) => (
                <tr key={session.id}>
                  <td className="mono">{session.id}</td>
                  <td className="mono">{session.accountId}</td>
                  <td>{session.gpu}</td>
                  <td><Chip tone="warm">{session.state}</Chip></td>
                  <td className="table-meta">{formatDateTime(session.leaseExpiresAt, lang)}</td>
                  <td className="mono">{session.jobId}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Panel>

      <Panel title={t("resources.accounts")} className="table-panel">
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
            {inventory.accounts.map((account) => (
              <tr key={account.id}>
                <td><span className="table-title">{account.label}</span><span className="table-meta mono">{account.id}</span></td>
                <td>{account.region || "—"}</td>
                <td className="is-numeric mono">{formatCredits(account.credits, lang)}</td>
                <td className="is-numeric mono">{account.activeSessions}</td>
                <td>{account.eligible.join(" · ")}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </Panel>
    </div>
  );
}
