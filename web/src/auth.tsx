import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { ApiError, api, setAuthToken, type User } from "./api";

const TOKEN_KEY = "cosharelab.token";
const USER_KEY = "cosharelab.user";

interface RegisterPayload {
  username: string;
  displayName: string;
  password: string;
  inviteCode: string;
}

interface AuthContextValue {
  user: User | null;
  ready: boolean;
  login: (username: string, password: string) => Promise<void>;
  register: (payload: RegisterPayload) => Promise<void>;
  changePassword: (current: string, next: string) => Promise<void>;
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
        try {
          localStorage.setItem(USER_KEY, JSON.stringify(response.user));
        } catch {
          // The in-memory session still works when storage is unavailable.
        }
        setReady(true);
      })
      .catch((cause) => {
        if (!alive) return;
        // Only a definitive auth rejection signs the user out. A transient
        // 500/timeout must not destroy a still-valid local session.
        if (cause instanceof ApiError && cause.status === 401) {
          clear();
          return;
        }
        setReady(true);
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

  const adopt = useCallback((token: string, user: User) => {
    setAuthToken(token);
    setToken(token);
    setUser(user);
    setReady(true);
    try {
      localStorage.setItem(TOKEN_KEY, token);
      localStorage.setItem(USER_KEY, JSON.stringify(user));
    } catch {
      // Session remains usable in memory.
    }
  }, []);

  const login = useCallback(async (username: string, password: string) => {
    const response = await api.login(username, password);
    adopt(response.token, response.user);
  }, [adopt]);

  const register = useCallback(async (payload: RegisterPayload) => {
    const response = await api.register(payload);
    adopt(response.token, response.user);
  }, [adopt]);

  const changePassword = useCallback(async (current: string, next: string) => {
    if (!user) throw new Error("not signed in");
    const response = await api.changePassword(current, next);
    adopt(response.token, user);
  }, [adopt, user]);

  const logout = useCallback(async () => {
    try {
      await api.logout();
    } catch {
      // The local session is cleared regardless of server reachability.
    }
    clear();
  }, [clear]);

  const value = useMemo(
    () => ({ user, ready, login, register, changePassword, logout }),
    [user, ready, login, register, changePassword, logout],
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
