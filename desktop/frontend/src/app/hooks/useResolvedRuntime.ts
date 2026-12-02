import { useEffect, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { Session, SessionRuntime } from "../../types";

/**
 * Core's checkout of a worktree session (GetSessionRuntime): the path its Host row does not carry. It is
 * read once per session and recorded branch; anything else (a local or unrecorded row, a read in flight
 * or failed) answers undefined, which leaves the checkout unknown rather than guessed.
 */
export function useResolvedRuntime(session: Session | undefined): SessionRuntime | undefined {
  const id = session?.runtime?.kind === "worktree" ? session.id : "";
  const branch = session?.runtime?.branch ?? "";
  const [resolved, setResolved] = useState<{ key: string; runtime: SessionRuntime } | null>(null);
  const key = id ? `${id}\n${branch}` : "";
  useEffect(() => {
    if (!id) return;
    let cancelled = false;
    bridge.sessionRuntime(id).then(
      (runtime) => { if (!cancelled) setResolved({ key, runtime }); },
      () => { if (!cancelled) setResolved(null); },
    );
    return () => { cancelled = true; };
  }, [id, key]);
  return key && resolved?.key === key ? resolved.runtime : undefined;
}
