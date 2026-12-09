import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { api, setAuthToken, type User } from "./api";

const TOKEN_KEY = "cosharelab.token";
const USER_KEY = "cosharelab.user";

interface AuthContextValue {
  user: User | null;
  ready: boolean;
  login: (username: string, password: string) => Promise<void>;
  logout: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

function storedUser(): User | null {
  try {
    const raw = localStorage.getItem(USER_KEY);
    return raw ? (JSON.parse(raw) as User) : null;
  } catch {
    return null;
  }
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [token, setToken] = useState<string | null>(() => {
    try {
      const stored = localStorage.getItem(TOKEN_KEY);
      setAuthToken(stored);
      return stored;
    } catch {
      return null;
    }
  });
  const [user, setUser] = useState<User | null>(() => (token ? storedUser() : null));
  const [ready, setReady] = useState(() => !token || user !== null);

  const clear = useCallback(() => {
    setAuthToken(null);
    setToken(null);
    setUser(null);
    setReady(true);
    try {
      localStorage.removeItem(TOKEN_KEY);
      localStorage.removeItem(USER_KEY);
    } catch {
      // Storage may be blocked; the in-memory session is still cleared.
    }
  }, []);

  useEffect(() => {
    if (!token) {
      setReady(true);
      return;
    }
    let alive = true;
    api
      .me()
      .then((response) => {
        if (!alive) return;
        setUser(response.user);
        localStorage.setItem(USER_KEY, JSON.stringify(response.user));
        setReady(true);
      })
      .catch(() => {
        if (alive) clear();
      });
    return () => {
      alive = false;
    };
  }, [token, clear]);

  useEffect(() => {
    const onUnauthorized = () => clear();
    window.addEventListener("cosharelab:unauthorized", onUnauthorized);
    return () => window.removeEventListener("cosharelab:unauthorized", onUnauthorized);
  }, [clear]);

  const login = useCallback(async (username: string, password: string) => {
    const response = await api.login(username, password);
    setAuthToken(response.token);
    setToken(response.token);
    setUser(response.user);
    setReady(true);
    localStorage.setItem(TOKEN_KEY, response.token);
    localStorage.setItem(USER_KEY, JSON.stringify(response.user));
  }, []);

  const logout = useCallback(async () => {
    try {
      await api.logout();
    } catch {
      // The local session is cleared regardless of server reachability.
    }
    clear();
  }, [clear]);

  const value = useMemo(
    () => ({ user, ready, login, logout }),
    [user, ready, login, logout],
  );
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const context = useContext(AuthContext);
  if (!context) {
    throw new Error("useAuth must be used inside AuthProvider");
  }
  return context;
}
