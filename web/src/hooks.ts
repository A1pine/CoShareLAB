import { useCallback, useEffect, useRef, useState } from "react";

export interface PollingState<T> {
  data: T | null;
  error: string | null;
  loading: boolean;
  updatedAt: number | null;
  reload: () => void;
}

/** Polls a loader while the component is mounted. The interval is deliberately
 * gentle: the control plane is the source of truth, not the browser. */
export function usePolling<T>(
  loader: () => Promise<T>,
  deps: unknown[],
  intervalMs = 2500,
): PollingState<T> {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [updatedAt, setUpdatedAt] = useState<number | null>(null);
  const [nonce, setNonce] = useState(0);
  const loaderRef = useRef(loader);
  loaderRef.current = loader;
  const loadKey = JSON.stringify(deps);
  const loadKeyRef = useRef(loadKey);

  const reload = useCallback(() => setNonce((value) => value + 1), []);

  useEffect(() => {
    // A changed project/job context must not keep showing the previous
    // context's data (or let actions fire against its still-selected object).
    if (loadKeyRef.current !== loadKey) {
      loadKeyRef.current = loadKey;
      setData(null);
      setError(null);
      setUpdatedAt(null);
      setLoading(true);
    }
    let alive = true;
    let inFlight = false;

    const run = async () => {
      if (inFlight) return;
      inFlight = true;
      try {
        const next = await loaderRef.current();
        if (alive) {
          setData(next);
          setError(null);
          setUpdatedAt(Date.now());
        }
      } catch (cause) {
        if (alive) {
          setError(cause instanceof Error ? cause.message : String(cause));
        }
      } finally {
        inFlight = false;
        if (alive) setLoading(false);
      }
    };

    void run();
    const timer = window.setInterval(run, intervalMs);
    return () => {
      alive = false;
      window.clearInterval(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, intervalMs, nonce]);

  return { data, error, loading, updatedAt, reload };
}
