import { useEffect, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { Health, WorkspaceState } from "../../types";

/**
 * Core's storage health of the open project (GetHealth, the registered Embedded read of DT04-CR-14). It is
 * read again whenever the workspace state is replaced, as often as it rode along with the state before. A
 * failed read shows no health: a stale one would read as current.
 */
export function useStorageHealth(state: WorkspaceState): Health | undefined {
  const [health, setHealth] = useState<Health>();
  useEffect(() => {
    if (!state.workspace) {
      setHealth(undefined);
      return;
    }
    let cancelled = false;
    bridge.health().then(
      (next) => { if (!cancelled) setHealth(next ?? undefined); },
      () => { if (!cancelled) setHealth(undefined); },
    );
    return () => { cancelled = true; };
  }, [state]);
  return health;
}
