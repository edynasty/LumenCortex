import type { AppCopy } from "./i18n/app-copy";
import type { SessionDependent, WorktreeCleanup, WorktreeInspection } from "../types";

// "remove" unbinds the session from its worktree and keeps the session; "delete"
// deletes the session and, under the same rules, its worktree.
export type WorktreeCleanupMode = "remove" | "delete";

export type WorktreeCleanupTarget = {
  mode: WorktreeCleanupMode;
  sessionId: string;
  workspace?: string;
  workspaceGen?: number;
  checkoutIdentity?: string;
};

export type InspectedWorktreeOwner = {
  workspace: string;
  workspaceGen?: number;
  sessionId: string;
  checkoutIdentity: string;
  inspectionToken: string;
  /** Core's role for the inspected target ("" for a session without a worktree). */
  role?: WorktreeInspection["role"];
  /** The inspected HEAD and status digest, when Core reported them (an owner checkout). */
  head?: string;
  statusDigest?: string;
};

export type WorktreeCleanupChoice = {
  kind: "default" | "keepBranch" | "discard";
  cleanup: WorktreeCleanup;
};

export const cleanupChoiceLabel: Record<WorktreeCleanupMode, Record<WorktreeCleanupChoice["kind"] | "detach" | "retain", keyof AppCopy>> = {
  remove: {
    default: "worktreeRemoveSafe",
    detach: "worktreeDetach",
    retain: "worktreeRetain",
    keepBranch: "worktreeKeepBranch",
    discard: "worktreeDiscard",
  },
  delete: {
    default: "deleteSessionSafe",
    detach: "deleteSessionSafe",
    retain: "deleteSessionRetain",
    keepBranch: "deleteSessionKeepBranch",
    discard: "deleteSessionDiscard",
  },
};

export const cleanupRefusalLabel: Record<string, keyof AppCopy> = {
  busy: "errWorktreeBusy",
  runHeld: "worktreeRefusalRunHeld",
  dependents: "worktreeRefusalDependents",
  refused: "worktreeRefusalRefused",
  worktree_registration_pending: "worktreeRegistrationPending",
  worktree_auto_move_unsupported: "worktreeAutoMoveUnsupported",
};

export const cleanupDependentReason: Record<SessionDependent["reason"], keyof AppCopy> = {
  running: "dependentRunning",
  owns_worktree: "dependentOwnsWorktree",
  uncertain_worktree: "dependentUncertainWorktree",
  independent: "dependentIndependent",
};

/**
 * Attaches Desktop's immutable target-owner binding (workspace, generation, checkoutIdentity,
 * operation, inspectionToken) to a WorktreeCleanup payload whenever owner metadata is present
 * (always true for real Core InspectSessionWorktree and workspace-scoped dialogs, R3-SOL-07).
 *
 * It also carries the inspected HEAD and status digest. Desktop requires both for an existing owner
 * checkout and Core 1.3 checks the full confirmation again before any effect.
 */
export function buildBoundWorktreeCleanup(
  base: WorktreeCleanup,
  mode: WorktreeCleanupMode,
  target: WorktreeCleanupTarget,
  inspected: InspectedWorktreeOwner,
  activeWorkspace: string,
  activeGeneration?: number,
): WorktreeCleanup {
  const boundWorkspace = inspected.workspace || target.workspace || activeWorkspace;
  const boundGen = inspected.workspaceGen ?? target.workspaceGen ?? activeGeneration;
  const hasBinding = Boolean(
    boundWorkspace ||
    (boundGen !== undefined && boundGen !== 0) ||
    inspected.inspectionToken ||
    target.checkoutIdentity !== undefined,
  );
  if (!hasBinding) return base;
  return {
    ...base,
    ...(boundWorkspace ? { expectedWorkspace: boundWorkspace } : {}),
    ...(boundGen !== undefined ? { expectedWorkspaceGeneration: boundGen } : {}),
    expectedCheckoutIdentity: inspected.checkoutIdentity,
    expectedOperation: mode,
    ...(inspected.inspectionToken ? { inspectionToken: inspected.inspectionToken } : {}),
    ...(inspected.head ? { expectedHead: inspected.head } : {}),
    ...(inspected.statusDigest ? { expectedStatusDigest: inspected.statusDigest } : {}),
  };
}

/** A discard destroys uncommitted work and is only honorable for an owner checkout. */
export function discardAllowedForRole(role: WorktreeInspection["role"] | undefined): boolean {
  return (role || "") === "owner";
}

// The choices worth offering for what Core inspected, safest first. Core enforces the
// matrix again under its exclusive lease (ADR-0005); this only avoids offering a choice
// Core is certain to refuse. A discard carries exactly the HEAD and status digest the
// user is shown, so newer work refuses it as stale instead of being destroyed.
export function worktreeCleanupChoices(inspection: WorktreeInspection, mode: WorktreeCleanupMode): WorktreeCleanupChoice[] {
  const role = inspection.role || "";
  if (inspection.incomplete && (role === "owner" || !role)) return [];
  if (role === "") return mode === "delete" ? [{ kind: "default", cleanup: {} }] : [];
  if (role === "borrower") return [{ kind: "default", cleanup: {} }];
  if (role === "uncertain") return [{ kind: "keepBranch", cleanup: { keepBranch: true } }];

  const dirty = (inspection.dirtyFiles?.length ?? 0) > 0;
  const unapplied = (inspection.unappliedCommits?.length ?? 0) > 0;
  const ignored = (inspection.ignoredFiles?.length ?? 0) > 0;
  if (!dirty && !unapplied && !ignored) return [{ kind: "default", cleanup: {} }];

  const choices: WorktreeCleanupChoice[] = [];
  if (!dirty) choices.push({ kind: "keepBranch", cleanup: { keepBranch: true } });
  if (inspection.head && inspection.statusDigest && discardAllowedForRole(role)) {
    choices.push({
      kind: "discard",
      cleanup: { discard: { expectHead: inspection.head, expectStatusDigest: inspection.statusDigest } },
    });
  }
  return choices;
}
