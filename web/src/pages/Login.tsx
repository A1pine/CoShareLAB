import { useState, type FormEvent } from "react";
import { ApiError, type Lang } from "../api";
import { useAuth } from "../auth";
import { Button } from "../components";
import { useI18n } from "../i18n";

export function Login() {
  const { t, lang, setLang } = useI18n();
  const { login } = useAuth();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ message: string; action?: string } | null>(null);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!username.trim() || !password) {
      setError({ message: t("login.required") });
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await login(username.trim(), password);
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
            <h2>{t("login.title")}</h2>
            <p className="panel__subtitle">{t("login.subtitle")}</p>
          </header>

          <label className="field">
            <span className="field__label">{t("login.username")}</span>
            <input
              className="input"
              autoComplete="username"
              autoFocus
              value={username}
              onChange={(event) => setUsername(event.target.value)}
            />
          </label>
          <label className="field">
            <span className="field__label">{t("login.password")}</span>
            <input
              className="input"
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
            />
          </label>

          {error && (
            <div className="inline-error" role="alert">
              <strong>{error.message}</strong>
              {error.action && <p>{error.action}</p>}
            </div>
          )}

          <Button type="submit" variant="primary" loading={busy}>
            {busy ? t("login.signingIn") : t("login.signIn")}
          </Button>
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
