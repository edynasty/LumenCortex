import { useEffect, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { Health, WorkspaceState } from "../../types";

/**
 * Core's storage health of the open project. Refresh with workspace state, but never show a previous
 * workspace owner's health or retain health after a failed read.
 */
export function useStorageHealth(state: WorkspaceState): Health | undefined {
  const { workspace, workspaceGeneration } = state;
  const [reading, setReading] = useState<{ workspace: string; generation?: number; health: Health }>();
  useEffect(() => {
    if (!workspace) {
      setReading(undefined);
      return;
    }
    let cancelled = false;
    bridge.health().then(
      (health) => { if (!cancelled) setReading(health ? { workspace, generation: workspaceGeneration, health } : undefined); },
      () => { if (!cancelled) setReading(undefined); },
    );
    return () => { cancelled = true; };
  }, [state]);
  return reading?.workspace === workspace && reading.generation === workspaceGeneration ? reading.health : undefined;
}
