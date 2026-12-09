import { useEffect, useState, type FormEvent } from "react";
import { ApiError, api, type Lang } from "../api";
import { useAuth } from "../auth";
import { Button } from "../components";
import { useI18n } from "../i18n";

type Mode = "signin" | "register";

export function Login() {
  const { t, lang, setLang } = useI18n();
  const { login, register } = useAuth();
  const [mode, setMode] = useState<Mode>("signin");
  const [registrationEnabled, setRegistrationEnabled] = useState(true);
  const [configLoaded, setConfigLoaded] = useState(false);
  const [username, setUsername] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [inviteCode, setInviteCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ message: string; action?: string } | null>(null);

  useEffect(() => {
    let alive = true;
    api
      .authConfig()
      .then((config) => {
        if (!alive) return;
        setRegistrationEnabled(config.registrationEnabled);
        setConfigLoaded(true);
      })
      .catch(() => {
        if (alive) setConfigLoaded(true);
      });
    return () => {
      alive = false;
    };
  }, []);

  const switchMode = (next: Mode) => {
    setMode(next);
    setError(null);
    setPassword("");
    setConfirm("");
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!username.trim() || !password) {
      setError({ message: t("login.required") });
      return;
    }
    if (mode === "register") {
      if (!inviteCode.trim()) {
        setError({ message: t("register.inviteRequired") });
        return;
      }
      if (password.length < 8) {
        setError({ message: t("register.weakPassword") });
        return;
      }
      if (password !== confirm) {
        setError({ message: t("register.passwordMismatch") });
        return;
      }
    }
    setBusy(true);
    setError(null);
    try {
      if (mode === "signin") {
        await login(username.trim(), password);
      } else {
        await register({
          username: username.trim(),
          displayName: displayName.trim(),
          password,
          inviteCode: inviteCode.trim(),
        });
      }
    } catch (cause) {
      if (cause instanceof ApiError) {
        setError({ message: cause.message, action: cause.action });
      } else {
        setError({ message: cause instanceof Error ? cause.message : String(cause) });
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="login">
      <aside className="login__aside">
        <div className="login__brand">
          <svg className="brand__mark" viewBox="0 0 40 44" aria-hidden>
            <rect x="5" y="14" width="30" height="9" rx="2" fill="currentColor" opacity="0.18" />
            <rect x="5" y="21" width="30" height="9" rx="2" fill="currentColor" opacity="0.38" />
            <rect x="5" y="28" width="30" height="9" rx="2" fill="currentColor" opacity="0.72" />
            <circle cx="31" cy="11" r="4" fill="var(--copper)" />
          </svg>
          <strong>{t("app.name")}</strong>
        </div>
        <div className="login__statement">
          <p className="page-head__kicker">{t("login.kicker")}</p>
          <h1>{t("app.tagline")}</h1>
          <p>{t("login.intro")}</p>
        </div>
        <p className="login__note">{t("login.provisioned")}</p>
      </aside>

      <main className="login__main">
        <div className="login__lang">
          <LanguageSwitch lang={lang} setLang={setLang} />
        </div>
        <form className="login__card" onSubmit={submit}>
          <header>
            <p className="page-head__kicker">{t("login.kicker")}</p>
            <h2>{mode === "signin" ? t("login.title") : t("register.title")}</h2>
            <p className="panel__subtitle">
              {mode === "signin" ? t("login.subtitle") : t("register.subtitle")}
            </p>
          </header>

          {mode === "register" && (
            <label className="field">
              <span className="field__label">{t("register.inviteCode")}</span>
              <input
                className="input mono"
                value={inviteCode}
                onChange={(event) => setInviteCode(event.target.value)}
                placeholder={t("register.invitePlaceholder")}
                autoComplete="off"
              />
            </label>
          )}

          <label className="field">
            <span className="field__label">{t("login.username")}</span>
            <input
              className="input"
              autoComplete="username"
              autoFocus={mode === "signin"}
              value={username}
              onChange={(event) => setUsername(event.target.value)}
            />
          </label>

          {mode === "register" && (
            <label className="field">
              <span className="field__label">{t("register.displayName")}</span>
              <input
                className="input"
                value={displayName}
                onChange={(event) => setDisplayName(event.target.value)}
                placeholder={t("register.displayNamePlaceholder")}
                autoComplete="name"
              />
            </label>
          )}

          <label className="field">
            <span className="field__label">{t("login.password")}</span>
            <input
              className="input"
              type="password"
              autoComplete={mode === "signin" ? "current-password" : "new-password"}
              value={password}
              onChange={(event) => setPassword(event.target.value)}
            />
            {mode === "register" && <span className="field__hint">{t("register.passwordHint")}</span>}
          </label>

          {mode === "register" && (
            <label className="field">
              <span className="field__label">{t("register.confirmPassword")}</span>
              <input
                className="input"
                type="password"
                autoComplete="new-password"
                value={confirm}
                onChange={(event) => setConfirm(event.target.value)}
              />
            </label>
          )}

          {error && (
            <div className="inline-error" role="alert">
              <strong>{error.message}</strong>
              {error.action && <p>{error.action}</p>}
            </div>
          )}

          <Button type="submit" variant="primary" loading={busy}>
            {busy
              ? t("login.signingIn")
              : mode === "signin"
                ? t("login.signIn")
                : t("register.action")}
          </Button>

          <div className="login__switch">
            {mode === "signin" ? (
              registrationEnabled ? (
                <button type="button" onClick={() => switchMode("register")}>
                  {t("register.haveInvite")}
                </button>
              ) : (
                <span>{configLoaded ? t("register.closed") : ""}</span>
              )
            ) : (
              <button type="button" onClick={() => switchMode("signin")}>
                {t("register.backToSignIn")}
              </button>
            )}
          </div>

          <p className="login__hint">{t("login.hint")}</p>
        </form>
      </main>
    </div>
  );
}

function LanguageSwitch({ lang, setLang }: { lang: Lang; setLang: (lang: Lang) => void }) {
  return (
    <div className="lang" role="group" aria-label="Language">
      <button type="button" className={lang === "zh" ? "is-active" : ""} onClick={() => setLang("zh")}>
        中
      </button>
      <button type="button" className={lang === "en" ? "is-active" : ""} onClick={() => setLang("en")}>
        EN
      </button>
    </div>
  );
}
