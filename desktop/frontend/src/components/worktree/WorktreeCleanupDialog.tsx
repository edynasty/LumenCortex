import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import {
  buildBoundWorktreeCleanup,
  cleanupChoiceLabel,
  discardAllowedForRole,
  worktreeCleanupChoices,
  type InspectedWorktreeOwner,
  type WorktreeCleanupChoice,
  type WorktreeCleanupMode,
  type WorktreeCleanupTarget,
} from "../../lib/worktree-cleanup";
import type { WorktreeInspection, WorktreeRefusal } from "../../types";
import { Button } from "../primitives/Button";
import { Dialog } from "../primitives/Dialog";
import { WorktreeCleanupFeedback, WorktreeInspectionSummary } from "./WorktreeInspectionSummary";
import "./worktree-cleanup.css";

export type { WorktreeCleanupTarget };

type Props = {
  /** Canonical open workspace path; isolates dialog state and post-close completion per workspace (SR-04, R2-SOL-04). */
  workspace?: string;
  /** Monotonic generation of the open workspace; distinguishes A -> B -> A switches (R3 C1/C2, R3-SOL-07). */
  workspaceGeneration?: number;
  target: WorktreeCleanupTarget | null;
  labels: AppCopy;
  onClose: () => void;
  // Called after Core removed the worktree or deleted the session for the active workspace.
  onCompleted: (deletedSessionIds: string[]) => void;
  // Called when a committed deletion for an earlier workspace resolves AFTER switching away, so
  // that earlier workspace's cache/tombstones update without touching the newly active workspace (R3 C3).
  onCrossWorkspaceDeleted?: (deletedSessionIds: string[], targetWorkspace: string) => void;
};

// Removing a worktree and deleting a session both show Core's inspection first and
// offer only what it allows (ADR-0005). Core decides again under its exclusive lease:
// a refusal replaces the shown state with Core's fresh inspection, so the user always
// chooses against what is actually on disk.
export function WorktreeCleanupDialog({ workspace = "", workspaceGeneration, target, labels, onClose, onCompleted, onCrossWorkspaceDeleted }: Props) {
  const [inspection, setInspection] = useState<WorktreeInspection | null>(null);
  const [refusal, setRefusal] = useState<WorktreeRefusal | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const sessionId = target?.sessionId;
  const targetMode = target?.mode;
  const targetWorkspace = target?.workspace ?? "";
  const targetGen = target?.workspaceGen;
  const targetCheckout = target?.checkoutIdentity;
  // R2-SOL-04 / R3 C1: active workspace and generation MUST match the target's identity; switching
  // workspace A -> B (even with an identical sessionId) immediately invalidates any stale confirmation.
  const invalidated = Boolean(
    (targetWorkspace && workspace && targetWorkspace !== workspace) ||
    (targetGen !== undefined && workspaceGeneration !== undefined && targetGen !== workspaceGeneration),
  );
  // The dialog operation identity an answer belongs to (HB-D04, SR-04, R2-SOL-04): active workspace +
  // workspace generation + target workspace + sessionId + checkout + mode + instance + inspectSeq.
  const instance = useRef(0);
  const inspectSeq = useRef(0);
  const inFlightRun = useRef<number | null>(null);
  const activeWorkspaceRef = useRef(workspace);
  activeWorkspaceRef.current = workspace;
  const activeGenRef = useRef(workspaceGeneration);
  activeGenRef.current = workspaceGeneration;
  const inspectedOwnerRef = useRef<InspectedWorktreeOwner | null>(null);
  const onCompletedRef = useRef(onCompleted);
  onCompletedRef.current = onCompleted;
  const onCrossWorkspaceDeletedRef = useRef(onCrossWorkspaceDeleted);
  onCrossWorkspaceDeletedRef.current = onCrossWorkspaceDeleted;

  // Dialog re-runs its focus trap when onOpenChange changes identity, and parents pass
  // a fresh onClose on every render; route through a ref so focus stays put.
  const closeRef = useRef(onClose);
  closeRef.current = onClose;

  const acceptInspection = useCallback((
    value: WorktreeInspection,
    expectedSessionId: string,
    expectedWorkspace: string,
    expectedGen: number | undefined,
    expectedCheckout: string | undefined,
    operation: WorktreeCleanupMode,
  ): boolean => {
    if (value.sessionId && value.sessionId !== expectedSessionId) return false;
    const ownerWorkspace = value.workspace || expectedWorkspace;
    if (value.workspace && expectedWorkspace && value.workspace !== expectedWorkspace) return false;
    if (ownerWorkspace && activeWorkspaceRef.current && ownerWorkspace !== activeWorkspaceRef.current) return false;
    const ownerGen = value.workspaceGeneration ?? expectedGen;
    if (value.workspaceGeneration !== undefined && expectedGen !== undefined && value.workspaceGeneration !== expectedGen) return false;
    if (ownerGen !== undefined && activeGenRef.current !== undefined && ownerGen !== activeGenRef.current) return false;
    const identity = value.checkoutIdentity ?? "";
    if (expectedCheckout !== undefined && identity !== expectedCheckout) return false;
    inspectedOwnerRef.current = {
      workspace: ownerWorkspace,
      workspaceGen: ownerGen,
      sessionId: expectedSessionId,
      checkoutIdentity: identity,
      inspectionToken: (operation === "remove" ? value.removeInspectionToken : value.inspectionToken) ?? "",
      role: value.role ?? "",
      head: value.head ?? "",
      statusDigest: value.statusDigest ?? "",
    };
    setInspection(value);
    return true;
  }, []);

  useEffect(() => {
    const mine = ++instance.current;
    const reqId = ++inspectSeq.current;
    inFlightRun.current = null;
    inspectedOwnerRef.current = null;
    setInspection(null);
    setRefusal(null);
    setError("");
    setBusy(false);
    if (!sessionId || !targetMode) return;
    if (invalidated) {
      closeRef.current();
      return;
    }
    const reqWorkspace = workspace || targetWorkspace;
    const reqGen = workspaceGeneration ?? targetGen;
    bridge.inspectSessionWorktree(sessionId).then(
      (value) => {
        if (instance.current !== mine || inspectSeq.current !== reqId) return;
        if (workspace && activeWorkspaceRef.current && activeWorkspaceRef.current !== workspace) return;
        if (workspaceGeneration !== undefined && activeGenRef.current !== undefined && activeGenRef.current !== workspaceGeneration) return;
        if (!acceptInspection(value, sessionId, reqWorkspace, reqGen, targetCheckout, targetMode)) {
          closeRef.current();
        }
      },
      (err) => {
        if (instance.current !== mine || inspectSeq.current !== reqId) return;
        setError(String(err));
      },
    );
    return () => {
      if (instance.current === mine) instance.current += 1;
    };
  }, [workspace, workspaceGeneration, targetWorkspace, targetGen, targetCheckout, sessionId, targetMode, invalidated, acceptInspection]);

  const onOpenChange = useCallback((open: boolean) => {
    if (!open) closeRef.current();
  }, []);

  if (!target || invalidated) return null;
  const { mode } = target;

  async function run(choice: WorktreeCleanupChoice) {
    if (!target || invalidated) return;
    const mine = instance.current;
    if (inFlightRun.current === mine) return;
    const targetSessionId = target.sessionId;
    const opMode = target.mode;
    const opWorkspace = target.workspace || activeWorkspaceRef.current;
    const opGeneration = activeGenRef.current;
    // Final active-owner verification before issuing any mutating Host Delete / Remove call (R2-SOL-04, R3-SOL-07).
    if (target.workspace && activeWorkspaceRef.current && target.workspace !== activeWorkspaceRef.current) {
      closeRef.current();
      return;
    }
    if (target.workspaceGen !== undefined && activeGenRef.current !== undefined && target.workspaceGen !== activeGenRef.current) {
      closeRef.current();
      return;
    }
    const inspected = inspectedOwnerRef.current;
    if (!inspected || inspected.sessionId !== targetSessionId) return;
    if (inspected.workspace && activeWorkspaceRef.current && inspected.workspace !== activeWorkspaceRef.current) {
      closeRef.current();
      return;
    }
    if (inspected.workspaceGen !== undefined && activeGenRef.current !== undefined && inspected.workspaceGen !== activeGenRef.current) {
      closeRef.current();
      return;
    }
    if (target.checkoutIdentity !== undefined && inspected.checkoutIdentity !== target.checkoutIdentity) {
      closeRef.current();
      return;
    }
    // A discard destroys uncommitted work and Core only honors it for an owner checkout; for
    // a local or borrowed target planCleanup would ignore it silently. Never issue that call.
    if (choice.cleanup.discard && !discardAllowedForRole(inspected.role)) {
      setError(labels.worktreeRefusalChanged);
      return;
    }
    const boundCleanup = buildBoundWorktreeCleanup(
      choice.cleanup,
      opMode,
      target,
      inspected,
      activeWorkspaceRef.current,
      activeGenRef.current,
    );
    inFlightRun.current = mine;
    const current = () => instance.current === mine;
    setBusy(true);
    setError("");
    setRefusal(null);
    try {
      if (opMode === "delete") {
        // OPUS-R5-D01: read Core's inspection again immediately before the delete. The backend
        // compares this read with the inspection the user confirmed and accepts the confirmation only
        // when the target is unchanged; a changed target comes back as a stale refusal, and the dialog
        // shows Core's current state for a new choice. What is sent is always the user's confirmation,
        // never this read. A failed read is an error, and nothing is deleted.
        await bridge.inspectSessionWorktree(targetSessionId);
        if (!current()) return;
        if (activeGenRef.current !== opGeneration ||
            (opWorkspace && activeWorkspaceRef.current && activeWorkspaceRef.current !== opWorkspace)) {
          closeRef.current();
          return;
        }
        const outcome = await bridge.deleteSession(targetSessionId, boundCleanup);
        if (!outcome.refusal && !outcome.result) throw new Error("OUTCOME_UNKNOWN: session deletion returned no result");
        if (outcome.refusal) {
          if (current()) refused(outcome.refusal, mine, targetSessionId, opWorkspace, inspected.workspaceGen, target.checkoutIdentity, opMode);
          return;
        }
        // SR-04 + R3 C3: deletion committed on Core. Close the dialog only if still showing this operation.
        // Same workspace: notify onCompleted. Switched workspace: notify onCrossWorkspaceDeleted so the
        // departed workspace's tombstones update without mutating the newly active workspace.
        const deletedIds = [targetSessionId, ...(outcome.result?.deletedChildren ?? [])];
        if (current()) closeRef.current();
        const sameOwner = activeGenRef.current === opGeneration &&
          (!opWorkspace || !activeWorkspaceRef.current || activeWorkspaceRef.current === opWorkspace);
        if (sameOwner) {
          onCompletedRef.current(deletedIds);
        } else {
          onCrossWorkspaceDeletedRef.current?.(deletedIds, opWorkspace);
        }
      } else {
        const outcome = await bridge.removeSessionWorktree(targetSessionId, boundCleanup);
        if (!outcome.refusal && !outcome.result) throw new Error("OUTCOME_UNKNOWN: worktree removal returned no result");
        if (outcome.refusal) {
          if (current()) refused(outcome.refusal, mine, targetSessionId, opWorkspace, inspected.workspaceGen, target.checkoutIdentity, opMode);
          return;
        }
        if (current()) closeRef.current();
        if (activeGenRef.current === opGeneration &&
            (!opWorkspace || !activeWorkspaceRef.current || activeWorkspaceRef.current === opWorkspace)) {
          onCompletedRef.current([]);
        }
      }
    } catch (err) {
      if (!current()) return;
      if (/^(?:Error: )?(?:OUTCOME_UNKNOWN|RECONCILIATION_REQUIRED|cleanup_pending):/.test(String(err))) {
        inspectedOwnerRef.current = null;
        void Promise.allSettled([bridge.getSession(targetSessionId), bridge.eventsHistory(targetSessionId, "", 1)]);
      }
      setError(String(err));
    } finally {
      if (inFlightRun.current === mine) inFlightRun.current = null;
      if (current()) setBusy(false);
    }
  }

  function refused(
    value: WorktreeRefusal,
    mine: number,
    expectedSessionId: string,
    expectedWorkspace: string,
    expectedGen: number | undefined,
    expectedCheckout: string | undefined,
    operation: WorktreeCleanupMode,
  ) {
    if (value.code === "worktree_registration_pending" || value.code === "worktree_auto_move_unsupported") {
      // External resolution changes the confirmed target. Close and reopen to issue a new witness.
      inspectedOwnerRef.current = null;
      setRefusal(value);
      return;
    }
    setRefusal(value);
    // Embedded Remove may include advisory details; only a Host inspection can issue a new token.
    const refreshed = value.inspection;
    if (refreshed && (operation === "remove" ? refreshed.removeInspectionToken : refreshed.inspectionToken)) {
      if (!acceptInspection(refreshed, expectedSessionId, expectedWorkspace, expectedGen, expectedCheckout, operation)) closeRef.current();
      return;
    }
    const reqId = ++inspectSeq.current;
    inspectedOwnerRef.current = null;
    setInspection(null);
    bridge.inspectSessionWorktree(expectedSessionId).then(
      (next) => {
        if (instance.current !== mine || inspectSeq.current !== reqId) return;
        if (!acceptInspection(next, expectedSessionId, expectedWorkspace, expectedGen, expectedCheckout, operation)) {
          closeRef.current();
        }
      },
      (err) => {
        if (instance.current !== mine || inspectSeq.current !== reqId) return;
        setError(String(err));
      },
    );
  }

  const role = inspection?.role || "";
  const choices = inspection && inspectedOwnerRef.current ? worktreeCleanupChoices(inspection, mode) : [];

  return (
    <Dialog
      open
      title={mode === "delete" ? labels.deleteSessionTitle : labels.removeWorktreeTitle}
      description={mode === "delete" ? labels.deleteSessionBody : labels.removeWorktreeBody}
      closeLabel={labels.close}
      onOpenChange={onOpenChange}
      footer={
        <>
          <Button onClick={onClose}>{labels.cancel}</Button>
          {choices.map((choice) => {
            const kind = choice.kind === "default" && role === "borrower"
              ? "detach"
              : choice.kind === "keepBranch" && role === "uncertain" ? "retain" : choice.kind;
            return (
              <Button
                key={choice.kind}
                variant={choice.kind === "discard" ? "danger" : "secondary"}
                disabled={busy}
                onClick={() => void run(choice)}
              >
                {labels[cleanupChoiceLabel[mode][kind]] as string}
              </Button>
            );
          })}
        </>
      }
    >
      <div className="worktree-cleanup">
        {!inspection && !error && <p className="worktree-cleanup-note">{labels.worktreeChecking}</p>}
        {inspection && <WorktreeInspectionSummary inspection={inspection} labels={labels} />}
        <WorktreeCleanupFeedback refusal={refusal} error={error} labels={labels} />
      </div>
    </Dialog>
  );
}
