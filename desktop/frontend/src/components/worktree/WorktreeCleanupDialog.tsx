import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { presentError } from "../../lib/error-presentation";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { worktreeCleanupChoices, type WorktreeCleanupChoice, type WorktreeCleanupMode } from "../../lib/worktree-cleanup";
import type { SessionDependent, WorktreeInspection, WorktreeRefusal } from "../../types";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { Dialog } from "../primitives/Dialog";
import "./worktree-cleanup.css";

export type WorktreeCleanupTarget = {
  mode: WorktreeCleanupMode;
  sessionId: string;
  workspace?: string;
  workspaceGen?: number;
  checkoutPath?: string;
};

type Props = {
  /** Canonical open workspace path; isolates dialog state and post-close completion per workspace (SR-04, R2-SOL-04). */
  workspace?: string;
  /** Monotonic generation of the open workspace; distinguishes A -> B -> A switches (R3 C1/C2). */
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

const choiceLabel: Record<WorktreeCleanupMode, Record<WorktreeCleanupChoice["kind"] | "detach" | "retain", keyof AppCopy>> = {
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

const refusalLabel: Record<string, keyof AppCopy> = {
  busy: "errWorktreeBusy",
  runHeld: "worktreeRefusalRunHeld",
  dependents: "worktreeRefusalDependents",
  refused: "worktreeRefusalRefused",
};

const dependentReason: Record<SessionDependent["reason"], keyof AppCopy> = {
  running: "dependentRunning",
  owns_worktree: "dependentOwnsWorktree",
  uncertain_worktree: "dependentUncertainWorktree",
  independent: "dependentIndependent",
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
  const targetCheckout = target?.checkoutPath;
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
  const inspectedOwnerRef = useRef<{ workspace: string; sessionId: string; checkoutPath: string } | null>(null);
  const onCompletedRef = useRef(onCompleted);
  onCompletedRef.current = onCompleted;
  const onCrossWorkspaceDeletedRef = useRef(onCrossWorkspaceDeleted);
  onCrossWorkspaceDeletedRef.current = onCrossWorkspaceDeleted;

  // Dialog re-runs its focus trap when onOpenChange changes identity, and parents pass
  // a fresh onClose on every render; route through a ref so focus stays put.
  const closeRef = useRef(onClose);
  closeRef.current = onClose;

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
    bridge.inspectSessionWorktree(sessionId).then(
      (value) => {
        if (instance.current !== mine || inspectSeq.current !== reqId) return;
        if (workspace && activeWorkspaceRef.current && activeWorkspaceRef.current !== workspace) return;
        if (value.sessionId && value.sessionId !== sessionId) return;
        inspectedOwnerRef.current = { workspace: reqWorkspace, sessionId, checkoutPath: value.path ?? "" };
        setInspection(value);
      },
      (err) => {
        if (instance.current !== mine || inspectSeq.current !== reqId) return;
        setError(String(err));
      },
    );
    return () => {
      if (instance.current === mine) instance.current += 1;
    };
  }, [workspace, workspaceGeneration, targetWorkspace, targetGen, targetCheckout, sessionId, targetMode, invalidated]);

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
    // Final active-owner verification before issuing any mutating Host Delete / Remove call (R2-SOL-04).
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
    inFlightRun.current = mine;
    const current = () => instance.current === mine;
    setBusy(true);
    setError("");
    setRefusal(null);
    try {
      if (opMode === "delete") {
        const outcome = await bridge.deleteSession(targetSessionId, choice.cleanup);
        if (outcome.refusal) {
          if (current()) refused(outcome.refusal, mine, targetSessionId, opWorkspace);
          return;
        }
        // SR-04 + R3 C3: deletion committed on Core. Close the dialog only if still showing this operation.
        // Same workspace: notify onCompleted. Switched workspace: notify onCrossWorkspaceDeleted so the
        // departed workspace's tombstones update without mutating the newly active workspace.
        const deletedIds = [targetSessionId, ...(outcome.result?.deletedChildren ?? [])];
        if (current()) closeRef.current();
        if (!opWorkspace || !activeWorkspaceRef.current || activeWorkspaceRef.current === opWorkspace) {
          onCompletedRef.current(deletedIds);
        } else {
          onCrossWorkspaceDeletedRef.current?.(deletedIds, opWorkspace);
        }
      } else {
        const outcome = await bridge.removeSessionWorktree(targetSessionId, choice.cleanup);
        if (outcome.refusal) {
          if (current()) refused(outcome.refusal, mine, targetSessionId, opWorkspace);
          return;
        }
        if (current()) closeRef.current();
        if (!opWorkspace || !activeWorkspaceRef.current || activeWorkspaceRef.current === opWorkspace) {
          onCompletedRef.current([]);
        }
      }
    } catch (err) {
      if (current()) setError(String(err));
    } finally {
      if (inFlightRun.current === mine) inFlightRun.current = null;
      if (current()) setBusy(false);
    }
  }

  function refused(value: WorktreeRefusal, mine: number, expectedSessionId: string, expectedWorkspace: string) {
    setRefusal(value);
    if (value.inspection) {
      inspectedOwnerRef.current = { workspace: expectedWorkspace, sessionId: expectedSessionId, checkoutPath: value.inspection.path ?? "" };
      setInspection(value.inspection);
      return;
    }
    const reqId = ++inspectSeq.current;
    inspectedOwnerRef.current = null;
    setInspection(null);
    bridge.inspectSessionWorktree(expectedSessionId).then(
      (next) => {
        if (instance.current !== mine || inspectSeq.current !== reqId) return;
        if (expectedWorkspace && activeWorkspaceRef.current && activeWorkspaceRef.current !== expectedWorkspace) return;
        if (next.sessionId && next.sessionId !== expectedSessionId) return;
        inspectedOwnerRef.current = { workspace: expectedWorkspace, sessionId: expectedSessionId, checkoutPath: next.path ?? "" };
        setInspection(next);
      },
      (err) => {
        if (instance.current !== mine || inspectSeq.current !== reqId) return;
        setError(String(err));
      },
    );
  }

  const role = inspection?.role || "";
  const choices = inspection ? worktreeCleanupChoices(inspection, mode) : [];
  const refusalText = refusal ? (labels[refusalLabel[refusal.code] ?? "worktreeRefusalChanged"] as string) : "";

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
                {labels[choiceLabel[mode][kind]] as string}
              </Button>
            );
          })}
        </>
      }
    >
      <div className="worktree-cleanup">
        {!inspection && !error && <p className="worktree-cleanup-note">{labels.worktreeChecking}</p>}
        {inspection && <InspectionSummary inspection={inspection} labels={labels} />}
        {refusalText && (
          <div className="worktree-cleanup-refusal" role="alert">
            <Icon name="failed" size={14} />
            <div>
              <p>{refusalText}</p>
              {refusal?.dependents && (
                <ul>
                  {refusal.dependents.map((dependent) => (
                    <li key={dependent.sessionId}>
                      <code>{dependent.sessionId}</code> {labels[dependentReason[dependent.reason]] as string}
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </div>
        )}
        {error && (
          <div className="worktree-cleanup-refusal" role="alert">
            <Icon name="failed" size={14} />
            <p>{presentError(labels, error)}</p>
          </div>
        )}
      </div>
    </Dialog>
  );
}

function InspectionSummary({ inspection, labels }: { inspection: WorktreeInspection; labels: AppCopy }) {
  const role = inspection.role || "";
  if (role === "") return <p className="worktree-cleanup-note">{labels.worktreeNone}</p>;

  const dirty = inspection.dirtyFiles ?? [];
  const commits = inspection.unappliedCommits ?? [];
  const ignored = inspection.ignoredFiles ?? [];
  const atRisk = dirty.length + commits.length + ignored.length > 0;
  return (
    <>
      <dl className="worktree-cleanup-identity">
        {inspection.branch && (<><dt>{labels.worktreeRuntime}</dt><dd><code>{inspection.branch}</code></dd></>)}
        {inspection.path && (<><dt /><dd><code title={inspection.path}>{inspection.path}</code></dd></>)}
      </dl>
      {role === "borrower" && <p className="worktree-cleanup-note">{labels.worktreeBorrowed}</p>}
      {role === "uncertain" && (
        <p className="worktree-cleanup-note warning">{labels.worktreeUncertain} {inspection.uncertain}</p>
      )}
      {role === "owner" && !inspection.exists && <p className="worktree-cleanup-note">{labels.worktreeMissing}</p>}
      {role === "owner" && !atRisk && <p className="worktree-cleanup-note safe">{labels.worktreeNothingAtRisk}</p>}
      {role === "owner" && (
        <>
          <RiskList title={labels.worktreeDirtyFiles} items={dirty} />
          <RiskList title={labels.worktreeUnappliedCommits} items={commits.map((commit) => commit.slice(0, 10))} />
          <RiskList
            title={labels.worktreeIgnoredFiles}
            items={ignored}
            note={inspection.ignoredTruncated ? labels.worktreeListTruncated : undefined}
          />
        </>
      )}
    </>
  );
}

const shownItems = 8;

function RiskList({ title, items, note }: { title: string; items: string[]; note?: string }) {
  if (!items.length) return null;
  return (
    <section className="worktree-cleanup-risk">
      <h3>{title} <span>{items.length}</span></h3>
      <div className="worktree-cleanup-items">
        {items.slice(0, shownItems).map((item) => <code key={item}>{item}</code>)}
        {items.length > shownItems && <span>+{items.length - shownItems}</span>}
      </div>
      {note && <p className="worktree-cleanup-note">{note}</p>}
    </section>
  );
}
