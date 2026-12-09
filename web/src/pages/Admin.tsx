import { useState, type FormEvent } from "react";
import { ApiError, api, type Role, type User } from "../api";
import { useAuth } from "../auth";
import { Button, Chip, EmptyState, ErrorState, LoadingState, PageHeader, Panel, Stat } from "../components";
import { formatCredits, formatDateTime } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";

type Tab = "users" | "platform";

export function Admin() {
  const { t } = useI18n();
  const { user: current } = useAuth();
  const [tab, setTab] = useState<Tab>("users");

  return (
    <div className="page">
      <PageHeader
        kicker={t("nav.admin")}
        title={t("admin.title")}
        subtitle={t("admin.subtitle")}
        action={<Chip tone="copper">{t("role.admin")}</Chip>}
      />
      <div className="filters" role="tablist" aria-label={t("admin.title")}>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "users"}
          className={`filters__item ${tab === "users" ? "is-active" : ""}`}
          onClick={() => setTab("users")}
        >
          {t("admin.tabs.users")}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "platform"}
          className={`filters__item ${tab === "platform" ? "is-active" : ""}`}
          onClick={() => setTab("platform")}
        >
          {t("admin.tabs.platform")}
        </button>
      </div>
      {current && (tab === "users" ? <UsersPanel current={current} /> : <PlatformPanel />)}
    </div>
  );
}

function UsersPanel({ current }: { current: User }) {
  const { t, lang } = useI18n();
  const state = usePolling(api.adminUsers, [lang], 5000);
  const [secret, setSecret] = useState<{ username: string; password: string } | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);
  const [draft, setDraft] = useState({ username: "", displayName: "", role: "member" as Role });

  const run = async (key: string, action: () => Promise<void>) => {
    setBusy(key);
    setError(null);
    try {
      await action();
    } catch (cause) {
      if (cause instanceof ApiError) {
        setError(cause.action ? `${cause.message} · ${cause.action}` : cause.message);
      } else {
        setError(cause instanceof Error ? cause.message : String(cause));
      }
    } finally {
      setBusy(null);
    }
  };

  const createUser = async (event: FormEvent) => {
    event.preventDefault();
    await run("create", async () => {
      const response = await api.adminCreateUser(draft);
      setSecret({ username: response.user.username, password: response.password });
      setDraft({ username: "", displayName: "", role: "member" });
      state.reload();
    });
  };

  const update = (user: User, payload: { role?: Role; disabled?: boolean }) =>
    run(user.username, async () => {
      await api.adminUpdateUser(user.username, payload);
      state.reload();
    });

  const reset = (user: User) =>
    run(`reset:${user.username}`, async () => {
      const response = await api.adminResetPassword(user.username);
      setSecret({ username: user.username, password: response.password });
      state.reload();
    });

  const remove = (user: User) =>
    run(`delete:${user.username}`, async () => {
      await api.adminDeleteUser(user.username);
      setConfirmDelete(null);
      state.reload();
    });

  if (state.error && !state.data) {
    return <ErrorState message={state.error} onRetry={state.reload} />;
  }
  if (!state.data) return <LoadingState />;

  return (
    <div className="admin-stack">
      {secret && (
        <div className="secret" role="status">
          <div>
            <span className="secret__label">{t("admin.users.oneTimePassword")}</span>
            <strong className="secret__value mono">{secret.password}</strong>
            <span className="secret__user mono">{secret.username}</span>
          </div>
          <p>{t("admin.users.passwordOnce")}</p>
          <Button size="sm" onClick={() => setSecret(null)}>
            {t("admin.users.dismiss")}
          </Button>
        </div>
      )}

      {error && (
        <p className="inline-error" role="alert">
          {t("admin.users.error")}: {error}
        </p>
      )}

      <Panel title={t("admin.users.create")} subtitle={t("admin.users.createHint")}>
        <form className="user-create" onSubmit={createUser}>
          <label className="field">
            <span className="field__label">{t("admin.users.username")}</span>
            <input
              className="input"
              value={draft.username}
              placeholder={t("admin.users.usernamePlaceholder")}
              onChange={(event) => setDraft({ ...draft, username: event.target.value })}
              required
            />
          </label>
          <label className="field">
            <span className="field__label">{t("admin.users.displayName")}</span>
            <input
              className="input"
              value={draft.displayName}
              placeholder={t("admin.users.namePlaceholder")}
              onChange={(event) => setDraft({ ...draft, displayName: event.target.value })}
            />
          </label>
          <label className="field">
            <span className="field__label">{t("admin.users.role")}</span>
            <select
              className="select"
              value={draft.role}
              onChange={(event) => setDraft({ ...draft, role: event.target.value as Role })}
            >
              <option value="member">{t("role.member")}</option>
              <option value="admin">{t("role.admin")}</option>
            </select>
          </label>
          <Button type="submit" variant="primary" loading={busy === "create"}>
            {t("admin.users.createAction")}
          </Button>
        </form>
      </Panel>

      <Panel title={t("admin.users.title")} subtitle={t("admin.users.subtitle")} className="table-panel">
        {state.data.users.length === 0 ? (
          <EmptyState>{t("admin.users.empty")}</EmptyState>
        ) : (
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("admin.users.username")}</th>
                <th>{t("admin.users.role")}</th>
                <th>{t("admin.users.status")}</th>
                <th>{t("admin.users.created")}</th>
                <th>{t("admin.users.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {state.data.users.map((user) => {
                const self = user.username === current.username;
                return (
                  <tr key={user.id}>
                    <td>
                      <span className="user-cell">
                        <span className="member__avatar">{user.displayName.slice(0, 1)}</span>
                        <span>
                          <span className="table-title">{user.displayName}</span>
                          <span className="table-meta mono">
                            @{user.username}
                            {self ? ` · ${t("admin.users.self")}` : ""}
                          </span>
                        </span>
                      </span>
                    </td>
                    <td>
                      <select
                        className="select select--compact"
                        value={user.role}
                        disabled={self || busy === user.username}
                        onChange={(event) => update(user, { role: event.target.value as Role })}
                        aria-label={t("admin.users.role")}
                      >
                        <option value="member">{t("role.member")}</option>
                        <option value="admin">{t("role.admin")}</option>
                      </select>
                    </td>
                    <td>
                      <Chip tone={user.disabled ? "bad" : "live"} dot>
                        {user.disabled ? t("admin.users.statusDisabled") : t("admin.users.statusActive")}
                      </Chip>
                    </td>
                    <td className="table-meta">{formatDateTime(user.createdAt, lang)}</td>
                    <td>
                      <div className="row-actions">
                        <Button size="sm" onClick={() => reset(user)} loading={busy === `reset:${user.username}`}>
                          {t("admin.users.reset")}
                        </Button>
                        {!self && (
                          <Button
                            size="sm"
                            onClick={() => update(user, { disabled: !user.disabled })}
                            loading={busy === user.username}
                          >
                            {user.disabled ? t("admin.users.enable") : t("admin.users.disable")}
                          </Button>
                        )}
                        {!self && confirmDelete !== user.username && (
                          <Button size="sm" variant="danger" onClick={() => setConfirmDelete(user.username)}>
                            {t("admin.users.delete")}
                          </Button>
                        )}
                        {!self && confirmDelete === user.username && (
                          <>
                            <Button size="sm" variant="danger" onClick={() => remove(user)} loading={busy === `delete:${user.username}`}>
                              {t("admin.users.confirmDelete")}
                            </Button>
                            <Button size="sm" onClick={() => setConfirmDelete(null)}>
                              {t("admin.users.cancel")}
                            </Button>
                          </>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
        <p className="panel__aside">{t("admin.users.deleteHint")}</p>
      </Panel>
    </div>
  );
}

function PlatformPanel() {
  const { t, lang } = useI18n();
  const state = usePolling(api.admin, [lang], 3000);
  if (state.error && !state.data) return <ErrorState message={state.error} onRetry={state.reload} />;
  if (!state.data) return <LoadingState />;
  const { inventory, sessions, stats, connected } = state.data;

  return (
    <div className="admin-stack">
      <section className="wallet-strip">
        <Stat label={t("admin.stats.total")} value={stats.total} />
        <Stat label={t("admin.stats.active")} value={stats.active} tone="green" />
        <Stat label={t("admin.stats.events")} value={stats.events} />
        <Stat label={t("resources.accounts")} value={inventory.accounts.length} />
        <Stat label={t("common.sessions")} value={sessions.length} tone="copper" />
      </section>

      <Panel
        title={t("admin.sessions")}
        subtitle={t("admin.orphanHint")}
        className="table-panel"
        action={<Chip tone={connected ? "live" : "bad"} dot>{connected ? t("admin.connected") : t("header.offline")}</Chip>}
      >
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
