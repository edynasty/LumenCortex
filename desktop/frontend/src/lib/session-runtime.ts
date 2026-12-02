import type { Session, SessionRuntime, SessionRuntimeView } from "../types";

/**
 * Where a session runs, from its Host row: "local" is the project checkout, "worktree" its own checkout
 * (named by branch), "unknown" a row that records no binding. The row names no worktree path: it is filled
 * from `resolved` (Core's GetSessionRuntime answer for this session) when the caller has read it, and is
 * otherwise absent, so nothing decides by a checkout it cannot name (CP-F03).
 */
export function sessionRuntime(session: Session, workspace: string, resolved?: SessionRuntime): SessionRuntimeView {
  const kind = session.runtime?.kind;
  if (kind === "local") return { kind: "local", path: workspace };
  if (kind !== "worktree") return { kind: "unknown" };
  if (resolved?.kind === "worktree" && resolved.path) {
    return { kind: "worktree", path: resolved.path, branch: resolved.branch || session.runtime?.branch, base: resolved.base, head: resolved.head };
  }
  return { kind: "worktree", branch: session.runtime?.branch };
}
