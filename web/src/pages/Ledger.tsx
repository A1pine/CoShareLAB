import { api } from "../api";
import { Chip, EmptyState, ErrorState, LoadingState, PageHeader, Panel, Stat } from "../components";
import { formatCredits, formatDateTime } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";
import { Link } from "../router";

const KIND_TONE: Record<string, "live" | "warm" | "bad" | "quiet" | "copper"> = {
  GRANT: "quiet",
  HOLD: "copper",
  DEBIT: "bad",
  RELEASE: "live",
  CAPTURE: "warm",
  REFUND: "bad",
};

export function Ledger({ projectId, navigate }: { projectId: string; navigate?: (to: string) => void }) {
  const { t, lang } = useI18n();
  const state = usePolling(() => api.ledger(projectId), [projectId, lang], 3500);

  if (state.error && !state.data) return <div className="page"><ErrorState message={state.error} onRetry={state.reload} /></div>;
  if (!state.data) return <div className="page"><LoadingState /></div>;

  const { wallet, entries, reconciled, outstandingReserved } = state.data;

  return (
    <div className="page">
      <PageHeader
        kicker={projectId}
        title={t("ledger.title")}
        subtitle={t("ledger.subtitle")}
        action={<Chip tone={reconciled ? "live" : "bad"} dot>{reconciled ? t("ledger.reconciled") : t("ledger.broken")}</Chip>}
      />

      <section className="wallet-strip">
        <Stat label={t("common.available")} value={formatCredits(wallet.available, lang)} unit={t("common.credits")} />
        <Stat label={t("common.reserved")} value={formatCredits(wallet.reserved, lang)} unit={t("common.credits")} tone="copper" />
        <Stat label={t("common.spent")} value={formatCredits(wallet.spent, lang)} unit={t("common.credits")} />
        <Stat label={t("ledger.outstanding")} value={formatCredits(outstandingReserved, lang)} unit={t("common.credits")} />
        <Stat label={t("ledger.kind.GRANT")} value={formatCredits(wallet.granted, lang)} unit={t("common.credits")} />
      </section>

      <Panel title={t("ledger.title")} className="table-panel">
        {entries.length === 0 ? (
          <EmptyState>{t("ledger.empty")}</EmptyState>
        ) : (
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("ledger.table.time")}</th>
                <th>{t("ledger.table.kind")}</th>
                <th className="is-numeric">{t("ledger.table.amount")}</th>
                <th className="is-numeric">{t("ledger.table.balance")}</th>
                <th>{t("ledger.table.job")}</th>
                <th>{t("ledger.table.note")}</th>
              </tr>
            </thead>
            <tbody>
              {entries.map((entry) => (
                <tr key={entry.id}>
                  <td><span className="table-meta">{formatDateTime(entry.at, lang)}</span></td>
                  <td><Chip tone={KIND_TONE[entry.kind] ?? "quiet"}>{t(`ledger.kind.${entry.kind}`)}</Chip></td>
                  <td className="is-numeric mono">
                    {entry.kind === "CAPTURE" || entry.kind === "HOLD" || entry.kind === "DEBIT" ? "−" : "+"}
                    {formatCredits(entry.amount, lang)}
                  </td>
                  <td className="is-numeric mono">
                    {formatCredits(entry.available, lang)}
                    <span className="table-meta"> · r {formatCredits(entry.reserved, lang)}</span>
                  </td>
                  <td>
                    {entry.jobId ? (
                      navigate ? (
                        <Link to={`/jobs/${entry.jobId}`} navigate={navigate} className="table-title mono">
                          {entry.jobId.slice(-8)}
                        </Link>
                      ) : (
                        <span className="mono">{entry.jobId.slice(-8)}</span>
                      )
                    ) : (
                      "—"
                    )}
                  </td>
                  <td><span className="table-meta">{entry.note}</span></td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Panel>
    </div>
  );
}
