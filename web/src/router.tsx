import { useEffect, useState, type MouseEvent, type ReactNode } from "react";

export interface Route {
  path: string;
  navigate: (to: string) => void;
}

export function useRoute(): Route {
  const [path, setPath] = useState(() => window.location.pathname);

  useEffect(() => {
    const onPop = () => setPath(window.location.pathname);
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);

  const navigate = (to: string) => {
    if (to === window.location.pathname) return;
    window.history.pushState({}, "", to);
    setPath(to);
    window.scrollTo({ top: 0, behavior: "smooth" });
  };

  return { path, navigate };
}

export function Link({
  to,
  navigate,
  children,
  className,
  ariaCurrent,
}: {
  to: string;
  navigate: (to: string) => void;
  children: ReactNode;
  className?: string;
  ariaCurrent?: boolean;
}) {
  const onClick = (event: MouseEvent<HTMLAnchorElement>) => {
    if (event.metaKey || event.ctrlKey || event.shiftKey) return;
    event.preventDefault();
    navigate(to);
  };
  return (
    <a href={to} onClick={onClick} className={className} aria-current={ariaCurrent ? "page" : undefined}>
      {children}
    </a>
  );
}
