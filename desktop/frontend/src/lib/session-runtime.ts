import type { Session, SessionRuntime, SessionRuntimeView } from "../types";

/**
 * Where a session runs, from its Host row: "local" is the project checkout, "worktree" its own checkout
 * (named by branch), "unknown" a row that records no binding. The Host does not expose a worktree
 * path. Consumers that compare checkouts use the separate identity from Host inspection (CP-F03).
 */
export function sessionRuntime(session: Session, workspace: string, resolved?: SessionRuntime & { checkoutIdentity?: string }): SessionRuntimeView {
  const kind = session.runtime?.kind;
  if (kind === "local") return { kind: "local", path: workspace };
  if (kind !== "worktree") return { kind: "unknown" };
  if (resolved?.kind === "worktree") {
    return { kind: "worktree", branch: resolved.branch || session.runtime?.branch, base: resolved.base, head: resolved.head, owner: resolved.owner, checkoutIdentity: resolved.checkoutIdentity };
  }
  return { kind: "worktree", branch: session.runtime?.branch };
}
