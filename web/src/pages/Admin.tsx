import { useState, type FormEvent } from "react";
import { ApiError, api, type Invite, type Role, type User } from "../api";
import { useAuth } from "../auth";
import { Button, Chip, EmptyState, ErrorState, LoadingState, PageHeader, Panel, Stat } from "../components";
import { formatCredits, formatDateTime } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";

type Tab = "users" | "invites" | "credits" | "platform";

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
          aria-selected={tab === "invites"}
          className={`filters__item ${tab === "invites" ? "is-active" : ""}`}
          onClick={() => setTab("invites")}
        >
          {t("admin.tabs.invites")}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "credits"}
          className={`filters__item ${tab === "credits" ? "is-active" : ""}`}
          onClick={() => setTab("credits")}
        >
          {t("admin.tabs.credits")}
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
      {current &&
        (tab === "users" ? (
          <UsersPanel current={current} />
        ) : tab === "invites" ? (
          <InvitesPanel />
        ) : tab === "credits" ? (
          <CreditsPanel />
        ) : (
          <PlatformPanel />
        ))}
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
                    <td><span className="table-meta">{formatDateTime(user.createdAt, lang)}</span></td>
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


function InvitesPanel() {
  const { t, lang } = useI18n();
  const state = usePolling(api.adminInvites, [lang], 5000);
  const [secret, setSecret] = useState<{ hint: string; code: string } | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [confirmRevoke, setConfirmRevoke] = useState<string | null>(null);
  const [draft, setDraft] = useState({ maxUses: 1, expiresInHours: 168, note: "" });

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

  const create = async (event: FormEvent) => {
    event.preventDefault();
    await run("create", async () => {
      const response = await api.adminCreateInvite(draft);
      setSecret({ hint: response.invite.codeHint, code: response.code });
      state.reload();
    });
  };

  const revoke = (invite: Invite) =>
    run(`revoke:${invite.id}`, async () => {
      await api.adminRevokeInvite(invite.id);
      setConfirmRevoke(null);
      state.reload();
    });

  const status = (invite: Invite): { key: string; tone: "live" | "bad" | "warm" | "quiet" } => {
    if (invite.revoked) return { key: "admin.invites.revoked", tone: "bad" };
    if (invite.expiresAt && new Date(invite.expiresAt).getTime() <= Date.now()) {
      return { key: "admin.invites.expired", tone: "warm" };
    }
    if (invite.maxUses > 0 && invite.uses >= invite.maxUses) {
      return { key: "admin.invites.exhausted", tone: "quiet" };
    }
    return { key: "admin.invites.active", tone: "live" };
  };

  if (state.error && !state.data) return <ErrorState message={state.error} onRetry={state.reload} />;
  if (!state.data) return <LoadingState />;

  return (
    <div className="admin-stack">
      {secret && (
        <div className="secret" role="status">
          <div>
            <span className="secret__label">{t("admin.invites.code")}</span>
            <strong className="secret__value mono">{secret.code}</strong>
            <span className="secret__user mono">{secret.hint}</span>
          </div>
          <p>{t("admin.invites.codeOnce")}</p>
          <Button size="sm" onClick={() => setSecret(null)}>
            {t("admin.invites.dismiss")}
          </Button>
        </div>
      )}

      {error && (
        <p className="inline-error" role="alert">
          {t("admin.invites.error")}: {error}
        </p>
      )}

      <Panel title={t("admin.invites.create")} subtitle={t("admin.invites.subtitle")}>
        <form className="user-create" onSubmit={create}>
          <label className="field">
            <span className="field__label">{t("admin.invites.maxUses")}</span>
            <input
              className="input"
              type="number"
              min={1}
              max={100}
              value={draft.maxUses}
              onChange={(event) => setDraft({ ...draft, maxUses: Number(event.target.value) })}
            />
          </label>
          <label className="field">
            <span className="field__label">{t("admin.invites.expiresHours")}</span>
            <input
              className="input"
              type="number"
              min={1}
              max={2160}
              value={draft.expiresInHours}
              onChange={(event) => setDraft({ ...draft, expiresInHours: Number(event.target.value) })}
            />
          </label>
          <label className="field">
            <span className="field__label">{t("admin.invites.note")}</span>
            <input
              className="input"
              value={draft.note}
              placeholder={t("admin.invites.notePlaceholder")}
              onChange={(event) => setDraft({ ...draft, note: event.target.value })}
            />
          </label>
          <Button type="submit" variant="primary" loading={busy === "create"}>
            {t("admin.invites.createAction")}
          </Button>
        </form>
      </Panel>

      <Panel title={t("admin.invites.title")} subtitle={t("admin.invites.subtitle")} className="table-panel">
        {state.data.invites.length === 0 ? (
          <EmptyState>{t("admin.invites.empty")}</EmptyState>
        ) : (
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("admin.invites.hint")}</th>
                <th>{t("admin.invites.note")}</th>
                <th className="is-numeric">{t("admin.invites.uses")}</th>
                <th>{t("admin.invites.status")}</th>
                <th>{t("admin.invites.createdBy")}</th>
                <th>{t("admin.users.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {state.data.invites.map((invite) => {
                const state = status(invite);
                return (
                  <tr key={invite.id}>
                    <td className="mono">{invite.codeHint}</td>
                    <td><span className="table-meta">{invite.note || "—"}</span></td>
                    <td className="is-numeric mono">
                      {invite.uses} / {invite.maxUses > 0 ? invite.maxUses : "∞"}
                    </td>
                    <td><Chip tone={state.tone} dot>{t(state.key)}</Chip></td>
                    <td>
                      <span className="table-title">@{invite.createdBy}</span>
                      <span className="table-meta">{formatDateTime(invite.createdAt, lang)}</span>
                    </td>
                    <td>
                      {invite.revoked ? (
                        <span className="table-meta">—</span>
                      ) : confirmRevoke === invite.id ? (
                        <div className="row-actions">
                          <Button size="sm" variant="danger" onClick={() => revoke(invite)} loading={busy === `revoke:${invite.id}`}>
                            {t("admin.invites.revokeConfirm")}
                          </Button>
                          <Button size="sm" onClick={() => setConfirmRevoke(null)}>
                            {t("admin.invites.cancel")}
                          </Button>
                        </div>
                      ) : (
                        <Button size="sm" variant="danger" onClick={() => setConfirmRevoke(invite.id)}>
                          {t("admin.invites.revoke")}
                        </Button>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </Panel>
    </div>
  );
}


function CreditsPanel() {
  const { t, lang } = useI18n();
  const state = usePolling(api.adminCredits, [lang], 5000);
  const [amounts, setAmounts] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const adjust = async (username: string, sign: 1 | -1) => {
    const amount = Math.abs(Number(amounts[username] ?? 10));
    if (!amount || !Number.isFinite(amount)) return;
    setBusy(username);
    setError(null);
    try {
      await api.adminAdjustCredits(username, sign * amount);
      state.reload();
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

  if (state.error && !state.data) return <ErrorState message={state.error} onRetry={state.reload} />;
  if (!state.data) return <LoadingState />;
  const { totals, users, projects } = state.data;

  return (
    <div className="admin-stack">
      <section className="wallet-strip">
        <Stat label={t("admin.credits.totalGranted")} value={formatCredits(totals.granted, lang)} unit={t("common.credits")} />
        <Stat label={t("admin.credits.available")} value={formatCredits(totals.available, lang)} unit={t("common.credits")} />
        <Stat label={t("admin.credits.reserved")} value={formatCredits(totals.reserved, lang)} unit={t("common.credits")} tone="copper" />
        <Stat label={t("admin.credits.spent")} value={formatCredits(totals.spent, lang)} unit={t("common.credits")} />
        <Stat label={t("admin.credits.projects")} value={projects} />
      </section>

      {error && <p className="inline-error" role="alert">{t("admin.credits.error")}: {error}</p>}

      <Panel title={t("admin.credits.title")} subtitle={t("admin.credits.subtitle")} className="table-panel">
        {users.length === 0 ? (
          <EmptyState>{t("admin.credits.empty")}</EmptyState>
        ) : (
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("admin.credits.user")}</th>
                <th>{t("admin.users.role")}</th>
                <th className="is-numeric">{t("common.available")}</th>
                <th className="is-numeric">{t("common.reserved")}</th>
                <th className="is-numeric">{t("common.spent")}</th>
                <th className="is-numeric">{t("admin.credits.totalGranted")}</th>
                <th>{t("admin.credits.adjust")}</th>
              </tr>
            </thead>
            <tbody>
              {users.map((user) => (
                <tr key={user.username}>
                  <td>
                    <span className="table-title">{user.displayName}</span>
                    <span className="table-meta mono">@{user.username}</span>
                  </td>
                  <td><Chip tone={user.role === "admin" ? "copper" : "quiet"}>{t(`role.${user.role}`)}</Chip></td>
                  <td className="is-numeric mono">{formatCredits(user.wallet.available, lang)}</td>
                  <td className="is-numeric mono">{formatCredits(user.wallet.reserved, lang)}</td>
                  <td className="is-numeric mono">{formatCredits(user.wallet.spent, lang)}</td>
                  <td className="is-numeric mono">{formatCredits(user.wallet.granted, lang)}</td>
                  <td>
                    <div className="credit-adjust">
                      <input
                        className="input credit-adjust__input"
                        type="number"
                        min={1}
                        max={10000}
                        value={amounts[user.username] ?? "10"}
                        onChange={(event) =>
                          setAmounts((current) => ({ ...current, [user.username]: event.target.value }))
                        }
                        aria-label={t("admin.credits.amount")}
                      />
                      <Button size="sm" onClick={() => adjust(user.username, 1)} loading={busy === user.username}>
                        + {t("admin.credits.add")}
                      </Button>
                      <Button size="sm" variant="danger" onClick={() => adjust(user.username, -1)} loading={busy === user.username}>
                        − {t("admin.credits.reduce")}
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <p className="panel__aside">{t("admin.credits.hint")}</p>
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
                  <td><span className="table-meta">{formatDateTime(session.leaseExpiresAt, lang)}</span></td>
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
