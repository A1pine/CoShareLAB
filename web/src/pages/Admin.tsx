import { useState, type FormEvent } from "react";
import { ApiError, api, type Invite, type Role, type User } from "../api";
import { useAuth } from "../auth";
import { Button, Chip, EmptyState, ErrorState, LoadingState, PageHeader, Panel, Stat } from "../components";
import { formatCredits, formatDateTime } from "../format";
import { usePolling } from "../hooks";
import { useI18n } from "../i18n";

type Tab = "users" | "invites" | "credits" | "colab" | "proxies" | "shared" | "platform";

export function Admin() {
  const { t } = useI18n();
  const { user: current } = useAuth();
  const [tab, setTab] = useState<Tab>(() =>
    new URLSearchParams(window.location.search).has("colab") ? "colab" : "users",
  );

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
          aria-selected={tab === "colab"}
          className={`filters__item ${tab === "colab" ? "is-active" : ""}`}
          onClick={() => setTab("colab")}
        >
          {t("admin.tabs.colab")}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "proxies"}
          className={`filters__item ${tab === "proxies" ? "is-active" : ""}`}
          onClick={() => setTab("proxies")}
        >
          {t("admin.tabs.proxies")}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "shared"}
          className={`filters__item ${tab === "shared" ? "is-active" : ""}`}
          onClick={() => setTab("shared")}
        >
          {t("admin.tabs.shared")}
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
        ) : tab === "colab" ? (
          <ColabPanel />
        ) : tab === "proxies" ? (
          <ProxyPanel />
        ) : tab === "shared" ? (
          <SharedFoldersPanel />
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


function ColabPanel() {
  const { t, lang } = useI18n();
  const state = usePolling(api.adminColab, [lang], 6000);
  const cliState = usePolling(api.adminColabCLI, [lang], 60000);
  const proxiesState = usePolling(api.adminProxies, [lang], 8000);
  const proxies = proxiesState.data?.proxies ?? [];
  const [notice] = useState(() => new URLSearchParams(window.location.search).get("colab"));
  const [dev, setDev] = useState({ email: "", label: "", region: "local", proxyId: "" });
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [manual, setManual] = useState<{ authorizationUrl: string; callbackUrl: string; command: string } | null>(null);
  const [manualLink, setManualLink] = useState("");
  const [manualDone, setManualDone] = useState(false);
  const [cliDone, setCliDone] = useState(false);
  const [smokeResult, setSmokeResult] = useState<import("../api").ColabSmokeResult | null>(null);
  const [copied, setCopied] = useState<string | null>(null);
  const [confirmDisconnect, setConfirmDisconnect] = useState<string | null>(null);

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

  const connect = () =>
    run("connect", async () => {
      const response = await api.adminColabConnect();
      window.location.assign(response.authorizationUrl);
    });

  const devConnect = async (event: FormEvent) => {
    event.preventDefault();
    await run("dev-connect", async () => {
      await api.adminColabDevConnect({ ...dev, proxyId: dev.proxyId || undefined });
      setDev({ email: "", label: "", region: "local", proxyId: "" });
      state.reload();
    });
  };

  const copy = async (value: string, key: string) => {
    try {
      await navigator.clipboard.writeText(value);
    } catch {
      // Clipboard may be blocked; the value is still visible for manual copy.
    }
    setCopied(key);
    window.setTimeout(() => setCopied(null), 1600);
  };

  const runSmoke = () =>
    run("smoke", async () => {
      const result = await api.adminColabSmoke("T4");
      setSmokeResult(result);
      cliState.reload();
    });

  const connectCLI = () =>
    run("cli-connect", async () => {
      const email = cliState.data?.email ?? "";
      await api.adminColabCLIConnect({ label: email || "Colab CLI" });
      setCliDone(true);
      state.reload();
      cliState.reload();
    });

  const startManual = () =>
    run("manual-start", async () => {
      const response = await api.adminColabManualStart();
      setManual(response);
      setManualDone(false);
      setManualLink("");
    });

  const completeManual = async (event: FormEvent) => {
    event.preventDefault();
    if (!manualLink.trim()) return;
    await run("manual-complete", async () => {
      await api.adminColabManualComplete(manualLink.trim());
      setManual(null);
      setManualLink("");
      setManualDone(true);
      state.reload();
    });
  };

  const probe = (id: string) =>
    run(`probe:${id}`, async () => {
      await api.adminColabProbe(id);
      state.reload();
    });

  const disconnect = (id: string) =>
    run(`disconnect:${id}`, async () => {
      await api.adminColabDisconnect(id);
      setConfirmDisconnect(null);
      state.reload();
    });

  const assignProxy = (id: string, proxyId: string) =>
    run(`proxy:${id}`, async () => {
      await api.adminColabAssignProxy(id, proxyId);
      state.reload();
    });

  if (state.error && !state.data) return <ErrorState message={state.error} onRetry={state.reload} />;
  if (!state.data) return <LoadingState />;
  const { configured, devMode, provider, redirectUrl, scopes, accounts } = state.data;

  const statusTone = (status: string): "live" | "warm" | "bad" | "quiet" => {
    if (status === "connected") return "live";
    if (status === "busy") return "warm";
    if (status === "error" || status === "detached") return "bad";
    return "quiet";
  };

  return (
    <div className="admin-stack">
      {notice === "connected" && <div className="secret" role="status"><p>{t("admin.colab.connectedNotice")}</p></div>}
      {notice === "error" && <p className="inline-error" role="alert">{t("admin.colab.errorNotice")}</p>}

      <Panel
        title={t("admin.colab.title")}
        subtitle={t("admin.colab.subtitle")}
        action={<Chip tone={configured ? "live" : "warm"} dot>{configured ? t("admin.colab.configured") : t("admin.colab.notConfigured")}</Chip>}
      >
        <div className="colab-auth">
          <div className="colab-auth__main">
            {configured ? (
              <>
                <Button variant="primary" onClick={connect} loading={busy === "connect"}>
                  {busy === "connect" ? t("admin.colab.connecting") : t("admin.colab.connect")}
                </Button>
                <p className="panel__aside">{t("admin.colab.oauthHint")}</p>
              </>
            ) : (
              <>
                <h3 className="colab-auth__heading">{t("admin.colab.configureTitle")}</h3>
                <p className="panel__aside">{t("admin.colab.configureHint")}</p>
                <pre className="colab-auth__env">{`COLAB_OAUTH_CLIENT_ID=...
COLAB_OAUTH_CLIENT_SECRET=...
COLAB_OAUTH_REDIRECT_URL=${redirectUrl}`}</pre>
              </>
            )}
            <p className="panel__aside">{t("admin.colab.identityHint")}</p>
          </div>

          <dl className="definition definition--tight colab-auth__meta">
            <div><dt>{t("admin.colab.provider")}</dt><dd>{provider}</dd></div>
            <div><dt>{t("admin.colab.redirect")}</dt><dd className="mono">{redirectUrl}</dd></div>
            <div><dt>{t("admin.colab.scopes")}</dt><dd className="mono">{scopes.join(" ")}</dd></div>
          </dl>
        </div>

        <div className="cli-auth">
          <h3 className="colab-auth__heading">{t("admin.colab.cliTitle")}</h3>
          <p className="panel__aside">{t("admin.colab.cliHint")}</p>

          {cliState.error && !cliState.data && (
            <p className="inline-error" role="alert">{t("admin.colab.cliError")}: {cliState.error}</p>
          )}
          {!cliState.data && cliState.loading && (
            <p className="panel__aside">{t("admin.colab.cliChecking")}</p>
          )}

          {cliState.data && (
            <>
              <div className="cli-status">
                <Chip tone={cliState.data.installed ? "live" : "bad"} dot>
                  {cliState.data.installed ? t("admin.colab.cliInstalled") : t("admin.colab.cliMissing")}
                </Chip>
                <Chip tone={cliState.data.authenticated ? "live" : "warm"} dot>
                  {cliState.data.authenticated ? t("admin.colab.cliAuthenticated") : t("admin.colab.cliNotAuthenticated")}
                </Chip>
                {cliDone && <span className="cli-done">{t("admin.colab.cliDone")}</span>}
              </div>

              <dl className="definition definition--tight cli-meta">
                <div><dt>{t("admin.colab.cliVersion")}</dt><dd>{cliState.data.version || "—"}</dd></div>
                <div><dt>{t("admin.colab.cliAuthMode")}</dt><dd className="mono">{cliState.data.authMode}</dd></div>
                <div><dt>{t("admin.colab.cliEmail")}</dt><dd className="mono">{cliState.data.email || t("admin.colab.cliNoEmail")}</dd></div>
              </dl>

              {!cliState.data.installed && (
                <>
                  <p className="panel__aside">{t("admin.colab.cliMissingHint")}</p>
                  <CommandBlock
                    label={t("admin.colab.cliInstall")}
                    value={cliState.data.installCommand}
                    copyKey="cli-install"
                    copied={copied}
                    onCopy={copy}
                  />
                </>
              )}

              {cliState.data.installed && (
                <>
                  <p className="panel__aside">{t("admin.colab.cliAuthHint")}</p>
                  <CommandBlock
                    label={t("admin.colab.cliLogin")}
                    value={cliState.data.loginCommand}
                    copyKey="cli-login"
                    copied={copied}
                    onCopy={copy}
                  />
                  <CommandBlock
                    label={t("admin.colab.cliVerify")}
                    value={cliState.data.verifyCommand}
                    copyKey="cli-verify"
                    copied={copied}
                    onCopy={copy}
                  />
                </>
              )}

              {cliState.data.usage && (
                <>
                  <p className="colab-auth__heading">{t("admin.colab.cliUsage")}</p>
                  <pre className="cli-output">{cliState.data.usage}</pre>
                </>
              )}

              {cliState.data.error && (
                <p className="panel__aside">{cliState.data.error}</p>
              )}

              <div className="row-actions">
                <Button size="sm" onClick={cliState.reload} loading={cliState.loading}>
                  {t("admin.colab.cliRefresh")}
                </Button>
                {cliState.data.authenticated && (
                  <Button size="sm" variant="primary" onClick={connectCLI} loading={busy === "cli-connect"}>
                    {busy === "cli-connect" ? t("admin.colab.cliConnecting") : t("admin.colab.cliConnect")}
                  </Button>
                )}
              </div>

              <div className="smoke">
                <h4 className="colab-auth__heading">{t("admin.colab.smokeTitle")}</h4>
                <p className="panel__aside">{t("admin.colab.smokeHint")}</p>
                {cliState.data.authenticated ? (
                  <Button size="sm" onClick={runSmoke} loading={busy === "smoke"}>
                    {busy === "smoke" ? t("admin.colab.smokeRunning") : t("admin.colab.smokeRun")}
                  </Button>
                ) : (
                  <p className="panel__aside">{t("admin.colab.smokeNeedsAuth")}</p>
                )}

                {smokeResult && (
                  <div className="smoke-result">
                    <div className="row-actions">
                      <Chip tone={smokeResult.success ? "live" : "bad"} dot>
                        {smokeResult.success ? t("admin.colab.smokeSuccess") : t("admin.colab.smokeFailed")}
                      </Chip>
                      <span className="mono">{smokeResult.gpu}</span>
                      <span className="mono">{smokeResult.durationSeconds.toFixed(1)}s</span>
                    </div>
                    {smokeResult.result && (
                      <dl className="definition definition--tight">
                        <div><dt>{t("admin.colab.smokeGPU")}</dt><dd>{String(smokeResult.result.gpu ?? "—")}</dd></div>
                        <div><dt>{t("admin.colab.smokeAccuracy")}</dt><dd>{String(smokeResult.result.test_accuracy ?? "—")}</dd></div>
                        <div><dt>{t("admin.colab.smokeLoss")}</dt><dd>{String(smokeResult.result.train_loss ?? "—")}</dd></div>
                        <div><dt>{t("admin.colab.smokeSeconds")}</dt><dd>{String(smokeResult.result.seconds ?? "—")}</dd></div>
                      </dl>
                    )}
                    {smokeResult.error && <p className="panel__aside">{smokeResult.error}</p>}
                    <details className="disclosure">
                      <summary>{t("admin.colab.smokeOutput")}</summary>
                      <pre className="cli-output">{smokeResult.output}</pre>
                    </details>
                  </div>
                )}
              </div>
            </>
          )}
        </div>

        <div className="manual-auth">
            <h3 className="colab-auth__heading">{t("admin.colab.manualTitle")}</h3>
            <p className="panel__aside">{t("admin.colab.manualHint")}</p>

            {!configured ? (
              <p className="panel__aside">{t("admin.colab.manualNeedsOAuth")}</p>
            ) : (
              <>
            {manualDone && <p className="manual-done" role="status">{t("admin.colab.manualDone")}</p>}

            {!manual ? (
              <Button variant="primary" onClick={startManual} loading={busy === "manual-start"}>
                {t("admin.colab.manualGenerate")}
              </Button>
            ) : (
              <div className="manual-auth__steps">
                <p>{t("admin.colab.manualStep1")}</p>
                <div className="manual-command">
                  <code>{manual.command}</code>
                  <Button size="sm" onClick={() => copy(manual.command, "command")}>
                    {copied === "command" ? t("admin.colab.copied") : t("admin.colab.copy")}
                  </Button>
                </div>
                <div className="row-actions">
                  <Button
                    size="sm"
                    onClick={() => window.open(manual.authorizationUrl, "_blank", "noopener,noreferrer")}
                  >
                    {t("admin.colab.manualOpen")}
                  </Button>
                  <Button size="sm" onClick={startManual} loading={busy === "manual-start"}>
                    {t("admin.colab.manualRegenerate")}
                  </Button>
                </div>

                <p>{t("admin.colab.manualStep2")}</p>
                <div className="manual-command">
                  <code>{manual.callbackUrl}</code>
                  <Button size="sm" onClick={() => copy(manual.callbackUrl, "callback")}>
                    {copied === "callback" ? t("admin.colab.copied") : t("admin.colab.copy")}
                  </Button>
                </div>

                <p>{t("admin.colab.manualStep3")}</p>
                <form className="manual-complete" onSubmit={completeManual}>
                  <input
                    className="input mono"
                    value={manualLink}
                    placeholder={t("admin.colab.manualPastePlaceholder")}
                    onChange={(event) => setManualLink(event.target.value)}
                    aria-label={t("admin.colab.manualPaste")}
                  />
                  <Button type="submit" variant="primary" loading={busy === "manual-complete"}>
                    {busy === "manual-complete" ? t("admin.colab.manualCompleting") : t("admin.colab.manualComplete")}
                  </Button>
                </form>
              </div>
            )}
              </>
            )}
          </div>

        {!configured && (
          <div className="colab-dev">
            <h3 className="colab-auth__heading">{t("admin.colab.devTitle")}</h3>
            {devMode ? (
              <>
                <p className="panel__aside">{t("admin.colab.devHint")}</p>
                <form className="user-create colab-dev-form" onSubmit={devConnect}>
                  <label className="field">
                    <span className="field__label">{t("admin.colab.devEmail")}</span>
                    <input
                      className="input"
                      type="email"
                      value={dev.email}
                      onChange={(event) => setDev({ ...dev, email: event.target.value })}
                      required
                    />
                  </label>
                  <label className="field">
                    <span className="field__label">{t("admin.colab.devLabel")}</span>
                    <input
                      className="input"
                      value={dev.label}
                      onChange={(event) => setDev({ ...dev, label: event.target.value })}
                    />
                  </label>
                  <label className="field">
                    <span className="field__label">{t("admin.colab.devRegion")}</span>
                    <input
                      className="input"
                      value={dev.region}
                      onChange={(event) => setDev({ ...dev, region: event.target.value })}
                    />
                  </label>
                  <label className="field">
                    <span className="field__label">{t("admin.colab.proxy")}</span>
                    <select
                      className="select"
                      value={dev.proxyId}
                      onChange={(event) => setDev({ ...dev, proxyId: event.target.value })}
                    >
                      <option value="">{t("admin.colab.noProxy")}</option>
                      {proxies.map((proxy) => (
                        <option key={proxy.id} value={proxy.id}>
                          {proxy.label} · {proxy.endpoint}
                        </option>
                      ))}
                    </select>
                  </label>
                  <Button type="submit" variant="primary" loading={busy === "dev-connect"}>
                    {t("admin.colab.devConnect")}
                  </Button>
                </form>
              </>
            ) : (
              <p className="panel__aside">{t("admin.colab.devDisabled")}</p>
            )}
          </div>
        )}
      </Panel>

      {error && <p className="inline-error" role="alert">{t("admin.colab.error")}: {error}</p>}

      <Panel title={t("admin.colab.accounts")} subtitle={t("admin.colab.accountsHint")} className="table-panel">
        {accounts.length === 0 ? (
          <EmptyState>{t("admin.colab.empty")}</EmptyState>
        ) : (
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("admin.colab.accounts")}</th>
                <th>{t("admin.colab.region")}</th>
                <th>{t("admin.colab.proxy")}</th>
                <th>{t("admin.users.status")}</th>
                <th className="is-numeric">{t("admin.colab.credits")}</th>
                <th className="is-numeric">{t("admin.colab.sessions")}</th>
                <th>{t("admin.colab.lastProbe")}</th>
                <th>{t("admin.users.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {accounts.map((account) => (
                <tr key={account.id}>
                  <td>
                    <span className="table-title">{account.label}</span>
                    <span className="table-meta mono">{account.email}</span>
                    <span className="table-meta mono">
                      {account.mode === "oauth" ? t("admin.colab.modeOauth") : t("admin.colab.modeSimulated")}
                    </span>
                  </td>
                  <td>{account.region}</td>
                  <td>
                    <select
                      className="select select--compact"
                      value={account.proxyId ?? ""}
                      onChange={(event) => assignProxy(account.id, event.target.value)}
                      disabled={busy === `proxy:${account.id}`}
                      aria-label={t("admin.colab.proxy")}
                    >
                      <option value="">{t("admin.colab.noProxy")}</option>
                      {proxies.map((proxy) => (
                        <option key={proxy.id} value={proxy.id}>
                          {proxy.label}
                        </option>
                      ))}
                    </select>
                  </td>
                  <td>
                    <Chip tone={statusTone(account.status)} dot>
                      {t(`admin.colab.status${account.status.charAt(0).toUpperCase()}${account.status.slice(1)}`)}
                    </Chip>
                  </td>
                  <td className="is-numeric mono">{formatCredits(account.credits, lang)}</td>
                  <td className="is-numeric mono">{account.activeSessions}</td>
                  <td className="table-meta">{formatDateTime(account.lastProbeAt, lang)}</td>
                  <td>
                    <div className="row-actions">
                      <Button size="sm" onClick={() => probe(account.id)} loading={busy === `probe:${account.id}`}>
                        {t("admin.colab.probe")}
                      </Button>
                      {confirmDisconnect === account.id ? (
                        <>
                          <Button size="sm" variant="danger" onClick={() => disconnect(account.id)} loading={busy === `disconnect:${account.id}`}>
                            {t("admin.colab.confirmDisconnect")}
                          </Button>
                          <Button size="sm" onClick={() => setConfirmDisconnect(null)}>{t("admin.colab.cancel")}</Button>
                        </>
                      ) : (
                        <Button size="sm" variant="danger" onClick={() => setConfirmDisconnect(account.id)}>
                          {t("admin.colab.disconnect")}
                        </Button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Panel>
    </div>
  );
}



function CommandBlock({
  label,
  value,
  copyKey,
  copied,
  onCopy,
}: {
  label: string;
  value: string;
  copyKey: string;
  copied: string | null;
  onCopy: (value: string, key: string) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="cli-command">
      <span className="field__label">{label}</span>
      <div className="manual-command">
        <code>{value}</code>
        <Button size="sm" onClick={() => onCopy(value, copyKey)}>
          {copied === copyKey ? t("admin.colab.copied") : t("admin.colab.copy")}
        </Button>
      </div>
    </div>
  );
}

function ProxyPanel() {
  const { t, lang } = useI18n();
  const state = usePolling(api.adminProxies, [lang], 6000);
  const [draft, setDraft] = useState({ label: "", url: "" });
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);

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

  const add = async (event: FormEvent) => {
    event.preventDefault();
    await run("add", async () => {
      await api.adminAddProxy(draft);
      setDraft({ label: "", url: "" });
      state.reload();
    });
  };

  const test = (id: string) =>
    run(`test:${id}`, async () => {
      await api.adminTestProxy(id);
      state.reload();
    });

  const remove = (id: string) =>
    run(`delete:${id}`, async () => {
      await api.adminDeleteProxy(id);
      setConfirmDelete(null);
      state.reload();
    });

  if (state.error && !state.data) return <ErrorState message={state.error} onRetry={state.reload} />;
  if (!state.data) return <LoadingState />;
  const { proxies, summary } = state.data;

  const statusTone = (status: string): "live" | "warm" | "bad" | "quiet" => {
    if (status === "healthy") return "live";
    if (status === "degraded") return "warm";
    if (status === "down") return "bad";
    return "quiet";
  };
  const gradeTone = (grade: string): "live" | "warm" | "bad" | "quiet" => {
    if (grade === "excellent" || grade === "good") return "live";
    if (grade === "fair") return "warm";
    if (grade === "poor") return "bad";
    return "quiet";
  };

  return (
    <div className="admin-stack">
      <section className="wallet-strip">
        <Stat label={t("admin.proxies.total")} value={summary.total} />
        <Stat label={t("admin.proxies.healthy")} value={summary.healthy} tone="green" />
        <Stat label={t("admin.proxies.degraded")} value={summary.degraded} />
        <Stat label={t("admin.proxies.down")} value={summary.down} />
        <Stat label={t("admin.proxies.average")} value={summary.averageScore.toFixed(1)} />
      </section>

      <Panel title={t("admin.proxies.add")} subtitle={t("admin.proxies.subtitle")}>
        <form className="proxy-form" onSubmit={add}>
          <label className="field">
            <span className="field__label">{t("admin.proxies.label")}</span>
            <input
              className="input"
              value={draft.label}
              placeholder={t("admin.proxies.labelPlaceholder")}
              onChange={(event) => setDraft({ ...draft, label: event.target.value })}
            />
          </label>
          <label className="field">
            <span className="field__label">{t("admin.proxies.url")}</span>
            <input
              className="input mono"
              value={draft.url}
              placeholder={t("admin.proxies.urlPlaceholder")}
              required
              onChange={(event) => setDraft({ ...draft, url: event.target.value })}
            />
          </label>
          <Button type="submit" variant="primary" loading={busy === "add"}>
            {t("admin.proxies.addAction")}
          </Button>
        </form>
      </Panel>

      {error && <p className="inline-error" role="alert">{t("admin.proxies.error")}: {error}</p>}

      <Panel title={t("admin.proxies.title")} subtitle={t("admin.proxies.subtitle")} className="table-panel">
        {proxies.length === 0 ? (
          <EmptyState>{t("admin.proxies.empty")}</EmptyState>
        ) : (
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("admin.proxies.endpoint")}</th>
                <th>{t("admin.proxies.status")}</th>
                <th>{t("admin.proxies.ip")}</th>
                <th>{t("admin.proxies.geo")}</th>
                <th className="is-numeric">{t("admin.proxies.latency")}</th>
                <th className="is-numeric">{t("admin.proxies.successRate")}</th>
                <th>{t("admin.proxies.quality")}</th>
                <th>{t("admin.proxies.lastChecked")}</th>
                <th>{t("admin.users.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {proxies.map((proxy) => (
                <tr key={proxy.id}>
                  <td>
                    <span className="table-title">{proxy.label}</span>
                    <span className="table-meta mono">{proxy.endpoint}</span>
                  </td>
                  <td>
                    <Chip tone={statusTone(proxy.status)} dot>
                      {t(`admin.proxies.status.${proxy.status}`)}
                    </Chip>
                  </td>
                  <td className="mono">{proxy.ip || "—"}</td>
                  <td>
                    <span className="table-title">{proxy.country || "—"}{proxy.city ? ` · ${proxy.city}` : ""}</span>
                    <span className="table-meta">{proxy.org || "—"}</span>
                  </td>
                  <td className="is-numeric mono">{proxy.status === "untested" ? "—" : `${proxy.latencyMs} ms`}</td>
                  <td className="is-numeric mono">{proxy.successRate.toFixed(1)}%</td>
                  <td>
                    <Chip tone={gradeTone(proxy.grade)}>
                      {proxy.qualityScore} · {t(`admin.proxies.grade.${proxy.grade}`)}
                    </Chip>
                  </td>
                  <td className="table-meta">{formatDateTime(proxy.lastCheckedAt, lang)}</td>
                  <td>
                    <div className="row-actions">
                      <Button size="sm" onClick={() => test(proxy.id)} loading={busy === `test:${proxy.id}`}>
                        {t("admin.proxies.test")}
                      </Button>
                      {confirmDelete === proxy.id ? (
                        <>
                          <Button size="sm" variant="danger" onClick={() => remove(proxy.id)} loading={busy === `delete:${proxy.id}`}>
                            {t("admin.proxies.confirmDelete")}
                          </Button>
                          <Button size="sm" onClick={() => setConfirmDelete(null)}>{t("admin.proxies.cancel")}</Button>
                        </>
                      ) : (
                        <Button size="sm" variant="danger" onClick={() => setConfirmDelete(proxy.id)}>
                          {t("admin.proxies.delete")}
                        </Button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Panel>
    </div>
  );
}


function SharedFoldersPanel() {
  const { t, lang } = useI18n();
  const state = usePolling(api.adminSharedFolders, [lang], 10000);
  const rootState = usePolling(api.adminSharedRoot, [lang], 10000);
  const gdState = usePolling(api.adminGDrive, [lang], 15000);
  const [gdRemote, setGdRemote] = useState<string | null>(null);
  const [gdPath, setGdPath] = useState<string | null>(null);
  const [gdNotice, setGdNotice] = useState<string | null>(null);
  const [rootDraft, setRootDraft] = useState({ path: "", provider: "gdrive" as "local" | "gdrive" });
  const [alloc, setAlloc] = useState({ username: "", directory: "" });
  const [notice, setNotice] = useState<string | null>(null);
  const [draft, setDraft] = useState({ name: "", path: "", provider: "gdrive" as "local" | "gdrive" });
  const [acl, setAcl] = useState<Record<string, { username: string; permission: "read" | "write" }>>({});
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);

  const run = async (key: string, action: () => Promise<void>) => {
    setBusy(key);
    setError(null);
    try {
      await action();
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : cause instanceof Error ? cause.message : String(cause));
    } finally {
      setBusy(null);
    }
  };

  const saveConfig = async (event: FormEvent) => {
    event.preventDefault();
    await run("gd-config", async () => {
      await api.adminConfigureGDrive({
        remote: gdRemote ?? gdState.data?.remote ?? "gdrive",
        mountPath: gdPath ?? gdState.data?.mountPath ?? "~/Google Drive/CoShareLAB",
      });
      setGdRemote(null);
      setGdPath(null);
      gdState.reload();
    });
  };

  const gdTest = () =>
    run("gd-test", async () => {
      await api.adminTestGDrive();
      setGdNotice(t("admin.gdrive.testOk"));
      gdState.reload();
    });

  const gdMount = () =>
    run("gd-mount", async () => {
      await api.adminMountGDrive();
      setGdNotice(t("admin.gdrive.mountedOk"));
      gdState.reload();
    });

  const gdUnmount = () =>
    run("gd-unmount", async () => {
      await api.adminUnmountGDrive();
      setGdNotice(null);
      gdState.reload();
    });

  const useAsRoot = () =>
    run("gd-root", async () => {
      if (!gdState.data) return;
      await api.adminSetSharedRoot({ path: gdState.data.mountPath, provider: "gdrive" });
      setGdNotice(t("admin.gdrive.rootOk"));
      rootState.reload();
    });

  const saveRoot = async (event: FormEvent) => {
    event.preventDefault();
    await run("root", async () => {
      await api.adminSetSharedRoot(rootDraft);
      setNotice(null);
      rootState.reload();
    });
  };

  const allocate = async (event: FormEvent) => {
    event.preventDefault();
    await run("allocate", async () => {
      await api.adminAllocateShared(alloc);
      setAlloc({ username: "", directory: "" });
      setNotice(t("admin.shared.allocated"));
      rootState.reload();
      state.reload();
    });
  };

  const create = async (event: FormEvent) => {
    event.preventDefault();
    await run("create", async () => {
      await api.adminCreateSharedFolder(draft);
      setDraft({ name: "", path: "", provider: "gdrive" });
      state.reload();
    });
  };

  const grant = (folderId: string) => {
    const entry = acl[folderId] ?? { username: "", permission: "read" as const };
    if (!entry.username.trim()) return;
    return run(`acl:${folderId}`, async () => {
      await api.adminSetSharedACL(folderId, entry.username.trim(), entry.permission);
      setAcl((current) => ({ ...current, [folderId]: { ...entry, username: "" } }));
      state.reload();
    });
  };

  const revoke = (folderId: string, username: string) =>
    run(`acl:${folderId}`, async () => {
      await api.adminSetSharedACL(folderId, username, "");
      state.reload();
    });

  const remove = (id: string) =>
    run(`delete:${id}`, async () => {
      await api.adminDeleteSharedFolder(id);
      setConfirmDelete(null);
      state.reload();
    });

  if (state.error && !state.data) return <ErrorState message={state.error} onRetry={state.reload} />;
  if (!state.data) return <LoadingState />;

  return (
    <div className="admin-stack">
      <Panel
        title={t("admin.gdrive.title")}
        subtitle={t("admin.gdrive.hint")}
        action={gdState.data && (
          <div className="row-actions">
            <Chip tone={gdState.data.rcloneInstalled ? "live" : "bad"} dot>
              {gdState.data.rcloneInstalled ? t("admin.gdrive.installed") : t("admin.gdrive.missing")}
            </Chip>
            <Chip tone={gdState.data.remoteConfigured ? "live" : "warm"}>
              {gdState.data.remoteConfigured ? t("admin.gdrive.remoteReady") : t("admin.gdrive.remoteMissing")}
            </Chip>
            <Chip tone={gdState.data.mounted ? "live" : "quiet"}>
              {gdState.data.mounted ? t("admin.gdrive.mounted") : t("admin.gdrive.unmounted")}
            </Chip>
          </div>
        )}
      >
        {gdState.data && (
          <>
            {gdState.data.version && <p className="panel__aside mono">{gdState.data.version}</p>}
            {!gdState.data.rcloneInstalled && (
              <p className="panel__aside">{t("admin.gdrive.installHint")}: <code>{gdState.data.installHint}</code></p>
            )}
            {gdState.data.rcloneInstalled && !gdState.data.remoteConfigured && (
              <p className="panel__aside">{t("admin.gdrive.remoteHint")}: <code>{gdState.data.remoteHint}</code></p>
            )}
            <p className="panel__aside">{t("admin.gdrive.fuseHint")}: {gdState.data.fuseHint}</p>

            <form className="proxy-form" onSubmit={saveConfig}>
              <label className="field">
                <span className="field__label">{t("admin.gdrive.remote")}</span>
                <input className="input mono" value={gdRemote ?? gdState.data.remote}
                  onChange={(event) => setGdRemote(event.target.value)} />
              </label>
              <label className="field">
                <span className="field__label">{t("admin.gdrive.mountPath")}</span>
                <input className="input mono" value={gdPath ?? gdState.data.mountPath}
                  onChange={(event) => setGdPath(event.target.value)} />
              </label>
              <Button type="submit" loading={busy === "gd-config"}>
                {t("admin.gdrive.save")}
              </Button>
            </form>

            <div className="row-actions">
              <Button size="sm" onClick={gdTest} loading={busy === "gd-test"}
                disabled={!gdState.data.rcloneInstalled || !gdState.data.remoteConfigured}>
                {t("admin.gdrive.test")}
              </Button>
              {gdState.data.mounted ? (
                <Button size="sm" variant="danger" onClick={gdUnmount} loading={busy === "gd-unmount"}>
                  {t("admin.gdrive.unmount")}
                </Button>
              ) : (
                <Button size="sm" variant="primary" onClick={gdMount} loading={busy === "gd-mount"}
                  disabled={!gdState.data.rcloneInstalled || !gdState.data.remoteConfigured}>
                  {t("admin.gdrive.mount")}
                </Button>
              )}
              {gdState.data.mounted && (
                <Button size="sm" onClick={useAsRoot} loading={busy === "gd-root"}>
                  {t("admin.gdrive.setRoot")}
                </Button>
              )}
            </div>
            {gdNotice && <p className="notebook-notice" role="status">{gdNotice}</p>}
          </>
        )}
      </Panel>

      <Panel
        title={t("admin.shared.rootTitle")}
        subtitle={t("admin.shared.rootHint")}
        action={rootState.data?.configured ? <Chip tone="live" dot>{t("admin.shared.rootConfigured")}</Chip> : <Chip tone="warm">{t("admin.shared.rootUnset")}</Chip>}
      >
        {rootState.data?.configured && rootState.data.root ? (
          <div className="shared-root">
            <p className="mono">{rootState.data.root.path}</p>
            <div className="member-list">
              <Chip tone={rootState.data.root.provider === "gdrive" ? "copper" : "quiet"}>
                {t(`admin.shared.${rootState.data.root.provider}`)}
              </Chip>
              {(rootState.data.directories ?? []).map((directory) => (
                <span key={directory} className="member mono">{directory}</span>
              ))}
            </div>
          </div>
        ) : (
          <p className="panel__aside">{t("admin.shared.rootUnset")}</p>
        )}
        <form className="proxy-form" onSubmit={saveRoot}>
          <label className="field">
            <span className="field__label">{t("admin.shared.rootPath")}</span>
            <input className="input mono" value={rootDraft.path} required
              placeholder="~/Google Drive/My Drive/CoShareLAB"
              onChange={(event) => setRootDraft({ ...rootDraft, path: event.target.value })} />
          </label>
          <label className="field">
            <span className="field__label">{t("admin.shared.rootProvider")}</span>
            <select className="select" value={rootDraft.provider}
              onChange={(event) => setRootDraft({ ...rootDraft, provider: event.target.value as "local" | "gdrive" })}>
              <option value="gdrive">{t("admin.shared.gdrive")}</option>
              <option value="local">{t("admin.shared.local")}</option>
            </select>
          </label>
          <Button type="submit" variant="primary" loading={busy === "root"}>
            {t("admin.shared.rootSave")}
          </Button>
        </form>
      </Panel>

      {rootState.data?.configured && (
        <Panel title={t("admin.shared.allocateTitle")} subtitle={t("admin.shared.allocateHint")}>
          <form className="user-create" onSubmit={allocate}>
            <label className="field">
              <span className="field__label">{t("admin.shared.allocateUser")}</span>
              <input className="input" value={alloc.username} required
                onChange={(event) => setAlloc({ ...alloc, username: event.target.value })} />
            </label>
            <label className="field">
              <span className="field__label">{t("admin.shared.allocateDir")}</span>
              <input className="input" value={alloc.directory}
                placeholder={t("admin.shared.allocateDirPlaceholder")}
                onChange={(event) => setAlloc({ ...alloc, directory: event.target.value })} />
            </label>
            <Button type="submit" variant="primary" loading={busy === "allocate"}>
              {t("admin.shared.allocateAction")}
            </Button>
          </form>
          {notice && <p className="notebook-notice" role="status">{notice}</p>}
        </Panel>
      )}

      <Panel title={t("admin.shared.add")} subtitle={t("admin.shared.subtitle")}>
        <form className="user-create" onSubmit={create}>
          <label className="field">
            <span className="field__label">{t("admin.shared.name")}</span>
            <input className="input" value={draft.name}
              onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
          </label>
          <label className="field">
            <span className="field__label">{t("admin.shared.path")}</span>
            <input className="input mono" value={draft.path} required
              placeholder="~/Google Drive/Shared"
              onChange={(event) => setDraft({ ...draft, path: event.target.value })} />
          </label>
          <label className="field">
            <span className="field__label">{t("admin.shared.provider")}</span>
            <select className="select" value={draft.provider}
              onChange={(event) => setDraft({ ...draft, provider: event.target.value as "local" | "gdrive" })}>
              <option value="local">{t("admin.shared.local")}</option>
              <option value="gdrive">{t("admin.shared.gdrive")}</option>
            </select>
          </label>
          <Button type="submit" variant="primary" loading={busy === "create"}>
            {t("admin.shared.addAction")}
          </Button>
        </form>
        <p className="panel__aside">{t("admin.shared.pathHint")}</p>
      </Panel>

      {error && <p className="inline-error" role="alert">{t("admin.shared.error")}: {error}</p>}

      <Panel title={t("admin.shared.title")} className="table-panel">
        {state.data.folders.length === 0 ? (
          <EmptyState>{t("admin.shared.empty")}</EmptyState>
        ) : (
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("admin.shared.name")}</th>
                <th>{t("admin.shared.provider")}</th>
                <th>{t("admin.shared.acl")}</th>
                <th>{t("admin.users.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {state.data.folders.map((folder) => {
                const entry = acl[folder.id] ?? { username: "", permission: "read" as const };
                return (
                  <tr key={folder.id}>
                    <td>
                      <span className="table-title">{folder.name}</span>
                      <span className="table-meta mono">{folder.path}</span>
                    </td>
                    <td><Chip tone={folder.provider === "gdrive" ? "copper" : "quiet"}>{t(`admin.shared.${folder.provider}`)}</Chip></td>
                    <td>
                      <div className="member-list">
                        {Object.entries(folder.acl).length === 0 && <span className="table-meta">{t("common.none")}</span>}
                        {Object.entries(folder.acl).map(([username, permission]) => (
                          <span key={username} className="member">
                            @{username} · {permission}
                            <button type="button" className="member__remove" onClick={() => revoke(folder.id, username)}>×</button>
                          </span>
                        ))}
                      </div>
                      <div className="member-add">
                        <input className="input input--member" value={entry.username} placeholder={t("admin.shared.username")}
                          onChange={(event) => setAcl((current) => ({ ...current, [folder.id]: { ...entry, username: event.target.value } }))} />
                        <select className="select select--compact" value={entry.permission}
                          onChange={(event) => setAcl((current) => ({ ...current, [folder.id]: { ...entry, permission: event.target.value as "read" | "write" } }))}>
                          <option value="read">{t("admin.shared.read")}</option>
                          <option value="write">{t("admin.shared.write")}</option>
                        </select>
                        <Button size="sm" onClick={() => grant(folder.id)} loading={busy === `acl:${folder.id}`}>
                          {t("admin.shared.addAction")}
                        </Button>
                      </div>
                    </td>
                    <td>
                      {confirmDelete === folder.id ? (
                        <div className="row-actions">
                          <Button size="sm" variant="danger" onClick={() => remove(folder.id)} loading={busy === `delete:${folder.id}`}>
                            {t("admin.shared.confirmDelete")}
                          </Button>
                          <Button size="sm" onClick={() => setConfirmDelete(null)}>{t("admin.shared.cancel")}</Button>
                        </div>
                      ) : (
                        <Button size="sm" variant="danger" onClick={() => setConfirmDelete(folder.id)}>
                          {t("admin.shared.delete")}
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
