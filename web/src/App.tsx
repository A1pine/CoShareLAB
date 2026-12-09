import { useEffect, useMemo, useState } from "react";
import { api, type Project, type User } from "./api";
import { useAuth } from "./auth";
import { Chip, LoadingState } from "./components";
import { formatClock } from "./format";
import { usePolling } from "./hooks";
import { useI18n } from "./i18n";
import { Link, useRoute } from "./router";
import { Login } from "./pages/Login";
import { Workbench } from "./pages/Workbench";
import { Submit } from "./pages/Submit";
import { Queue } from "./pages/Queue";
import { Jobs } from "./pages/Jobs";
import { JobDetail } from "./pages/JobDetail";
import { Projects } from "./pages/Projects";
import { Ledger } from "./pages/Ledger";
import { Resources } from "./pages/Resources";
import { Admin } from "./pages/Admin";

const NAV = [
  { path: "/", key: "nav.workbench", index: "01" },
  { path: "/submit", key: "nav.submit", index: "02" },
  { path: "/queue", key: "nav.queue", index: "03" },
  { path: "/jobs", key: "nav.jobs", index: "04" },
  { path: "/projects", key: "nav.projects", index: "05" },
  { path: "/ledger", key: "nav.ledger", index: "06" },
  { path: "/resources", key: "nav.resources", index: "07" },
  { path: "/admin", key: "nav.admin", index: "08", adminOnly: true },
];

const PROJECT_KEY = "cosharelab.project";

export function App() {
  const { user, ready } = useAuth();
  if (!ready) {
    return (
      <div className="boot">
        <LoadingState />
      </div>
    );
  }
  if (!user) {
    return <Login />;
  }
  return <Console user={user} />;
}

function Console({ user }: { user: User }) {
  const { t, lang, setLang } = useI18n();
  const { logout } = useAuth();
  const route = useRoute();
  const projectsState = usePolling(api.projects, [lang, user.username], 15000);
  const projects = projectsState.data?.projects ?? [];
  const [projectId, setProjectId] = useState(() => localStorage.getItem(PROJECT_KEY) ?? "");

  useEffect(() => {
    if ((!projectId || !projects.some((project) => project.id === projectId)) && projects.length > 0) {
      setProjectId(projects[0].id);
    }
  }, [projectId, projects]);

  useEffect(() => {
    if (projectId) localStorage.setItem(PROJECT_KEY, projectId);
  }, [projectId]);

  useEffect(() => {
    const refresh = () => projectsState.reload();
    window.addEventListener("cosharelab:projects-changed", refresh);
    return () => window.removeEventListener("cosharelab:projects-changed", refresh);
  }, [projectsState.reload]);

  const project: Project | undefined = useMemo(
    () => projects.find((candidate) => candidate.id === projectId) ?? projects[0],
    [projectId, projects],
  );
  const activeProjectId = project?.id ?? "";

  const page = useMemo(() => {
    const path = route.path;
    if (path === "/admin" && user.role !== "admin") {
      return (
        <div className="page">
          <div className="error-panel" role="alert">
            <strong>{t("errors.forbidden")}</strong>
            <p>{t("errors.forbiddenHint")}</p>
          </div>
        </div>
      );
    }
    if (path === "/") return <Workbench projectId={activeProjectId} navigate={route.navigate} />;
    if (path === "/submit") return <Submit projectId={activeProjectId} navigate={route.navigate} />;
    if (path === "/queue") return <Queue projectId={activeProjectId} navigate={route.navigate} />;
    if (path === "/jobs") return <Jobs projectId={activeProjectId} navigate={route.navigate} />;
    if (path.startsWith("/jobs/")) {
      return <JobDetail jobId={decodeURIComponent(path.slice(6))} navigate={route.navigate} />;
    }
    if (path === "/projects") return <Projects projectId={activeProjectId} onSelect={setProjectId} />;
    if (path === "/ledger") return <Ledger projectId={activeProjectId} navigate={route.navigate} />;
    if (path === "/resources") return <Resources />;
    if (path === "/admin" && user.role === "admin") return <Admin />;
    return (
      <div className="page">
        <p className="empty">404 · {path}</p>
      </div>
    );
  }, [route.path, activeProjectId, user.role, t]);

  const nav = NAV.filter((item) => !item.adminOnly || user.role === "admin");

  return (
    <div className="shell">
      <aside className="rail">
        <Link to="/" navigate={route.navigate} className="brand">
          <BrandMark />
          <span className="brand__text">
            <strong>{t("app.name")}</strong>
            <span>{t("app.tagline")}</span>
          </span>
        </Link>

        <nav className="nav" aria-label="Primary">
          {nav.map((item) => {
            const active = item.path === "/" ? route.path === "/" : route.path.startsWith(item.path);
            return (
              <Link
                key={item.path}
                to={item.path}
                navigate={route.navigate}
                className={`nav__item ${active ? "is-active" : ""}`}
                ariaCurrent={active}
              >
                <span className="nav__index">{item.index}</span>
                <span className="nav__label">{t(item.key)}</span>
              </Link>
            );
          })}
        </nav>

        <div className="rail__foot">
          <div className="rail__meta">
            <span className="rail__meta-key">{t("header.project")}</span>
            <select
              className="select select--rail"
              value={activeProjectId}
              onChange={(event) => setProjectId(event.target.value)}
              aria-label={t("header.project")}
            >
              {projects.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name}
                </option>
              ))}
            </select>
          </div>
          <p className="rail__note">{t("workbench.walletNote")}</p>
        </div>
      </aside>

      <div className="main">
        <header className="topbar">
          <div className="topbar__left">
            {project ? (
              <>
                <span className="topbar__project">{project.name}</span>
                <span className="topbar__sep">/</span>
                <span className="topbar__owner">{project.ownerId}</span>
              </>
            ) : (
              <span className="topbar__project">—</span>
            )}
          </div>
          <div className="topbar__right">
            <Chip tone={projectsState.error ? "bad" : "live"} dot>
              {projectsState.error ? t("header.offline") : t("header.live")}
            </Chip>
            <span className="topbar__clock">{formatClock(new Date().toISOString(), lang)}</span>
            <div className="account">
              <span className="account__name">{user.displayName}</span>
              <span className="account__meta">
                @{user.username} · {t(`role.${user.role}`)}
              </span>
              <button type="button" className="account__logout" onClick={() => void logout()}>
                {t("header.signOut")}
              </button>
            </div>
            <div className="lang" role="group" aria-label={t("header.lang")}>
              <button
                type="button"
                className={lang === "zh" ? "is-active" : ""}
                onClick={() => setLang("zh")}
              >
                中
              </button>
              <button
                type="button"
                className={lang === "en" ? "is-active" : ""}
                onClick={() => setLang("en")}
              >
                EN
              </button>
            </div>
          </div>
        </header>

        <main className="content" key={lang}>
          {projectsState.loading && projects.length === 0 ? (
            <div className="page">
              <LoadingState />
            </div>
          ) : (
            page
          )}
        </main>
      </div>
    </div>
  );
}

function BrandMark() {
  return (
    <svg className="brand__mark" viewBox="0 0 40 44" aria-hidden>
      <rect x="5" y="14" width="30" height="9" rx="2" fill="currentColor" opacity="0.18" />
      <rect x="5" y="21" width="30" height="9" rx="2" fill="currentColor" opacity="0.38" />
      <rect x="5" y="28" width="30" height="9" rx="2" fill="currentColor" opacity="0.72" />
      <circle cx="31" cy="11" r="4" fill="var(--copper)" />
    </svg>
  );
}
