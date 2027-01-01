import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { GitStatus } from "../../types";
import { decorations, splitChanges } from "../../workbench/ide/git-status";
import type { CheckoutEndpoint } from "./checkout-endpoint";

export type CheckoutStatus = {
  /** Null until the first good answer for this project; a failed re-read keeps the last good one. */
  status: GitStatus | null;
  error: string;
  /** The last read failed and `status` is the one read before it (VS Code keeps showing it). */
  stale: boolean;
  loading: boolean;
  /** Bumped by every answer, so a view showing one file's changes can read them again. */
  revision: number;
  changes: ReturnType<typeof splitChanges>;
  decorations: ReturnType<typeof decorations>;
  refresh: () => Promise<void>;
};

/**
 * The Git status of the checkout the IDE works on (Source Control, Explorer decorations, the activity
 * bar's count). Read from Core the first time the IDE is shown for a checkout, again whenever the
 * window regains focus while the IDE is in front (another tool may have changed the checkout), and
 * after each Source Control action. Nothing polls. A failed re-read keeps the last good status and
 * marks it stale; another project or checkout starts empty, so one checkout's status never shows over
 * another's.
 */
export function useCheckoutStatus(workspace: string, endpoint: CheckoutEndpoint, enabled: boolean): CheckoutStatus {
  const [status, setStatus] = useState<GitStatus | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [revision, setRevision] = useState(0);
  // Answers for an earlier project or checkout, or older than the newest request, are dropped.
  const latest = useRef(0);
  const active = useRef<CheckoutEndpoint>();

  const refresh = useCallback(async () => {
    // A Git action may settle after its original checkout is no longer in front.
    // Refresh the committed view, not the endpoint held by that action's render.
    const current = active.current;
    if (!current) return;
    const request = ++latest.current;
    setLoading(true);
    try {
      const next = await current.git.status();
      if (request !== latest.current) return;
      setStatus(next);
      setError("");
    } catch (err) {
      if (request !== latest.current) return;
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (request === latest.current) {
        setLoading(false);
        setRevision((value) => value + 1);
      }
    }
  }, []);

  useLayoutEffect(() => {
    active.current = workspace ? endpoint : undefined;
    setStatus(null);
    setError("");
    setLoading(false);
    return () => { active.current = undefined; ++latest.current; };
  }, [workspace, endpoint]);

  const answered = status !== null || error !== "";
  useEffect(() => {
    if (enabled && workspace && !answered && !loading) void refresh();
  }, [enabled, workspace, endpoint, answered, loading, refresh]);

  useEffect(() => {
    if (!enabled || !workspace) return;
    const onFocus = () => void refresh();
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [enabled, workspace, refresh]);

  const files = status?.files;
  const changes = useMemo(() => splitChanges(files ?? []), [files]);
  const marks = useMemo(() => decorations(files ?? []), [files]);
  const stale = status !== null && error !== "";
  return { status, error, stale, loading, revision, changes, decorations: marks, refresh };
}
