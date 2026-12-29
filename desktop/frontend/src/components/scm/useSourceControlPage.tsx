/*
 * The Source Control page: the project's checkout and every worktree a thread works in, and what is in the
 * one chosen. Everything on it is Core's. It is read while the page is in front, again after an action, and
 * when the window comes back to the front.
 */
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { sessionPhase } from "../../lib/session-phase";
import { sessionRuntime } from "../../lib/session-runtime";
import { sessionUI } from "../../lib/session-ui";
import type { Session, SessionRuntime, WorktreeConflictReport, WorktreeInspection } from "../../types";
import { RegionBanner } from "../primitives/ContributionBoundary";
import type { WorktreeCleanupTarget } from "../worktree/WorktreeCleanupDialog";
import type { ScmGraphWorktree } from "./ScmBranchGraph";
import { ScmCheckouts, type ScmPending, type ScmWorktree } from "./ScmCheckouts";
import { ScmCheckoutView } from "./ScmCheckoutView";
import { ScmConflicts, ScmNote } from "./ScmNote";
import { ScmWorktreeView } from "./ScmWorktreeView";
import "./scm.css";

/** Worktrees read and listed, the most recently active first. */
const WORKTREE_BOUND = 30;

type Input = {
  enabled: boolean;
  workspace: string;
  sessions: Session[];
  activeRunIds: ReadonlySet<string>;
  checkout: "main" | string;
  labels: AppCopy;
  onSelectCheckout: (checkout: "main" | string) => void;
  onOpenThread: (sessionId: string) => void;
  onCleanupWorktree: (target: WorktreeCleanupTarget) => void;
  /** Opens a file in the IDE: in a thread's checkout, or in the project's. */
  onOpenFileInIde?: (sessionId: string | undefined, path: string, line?: number) => void;
};

type Reads = {
  /** Changed files of the project's checkout; null when Core could not read it, absent until it was asked. */
  changed?: number | null;
  /** By session. A worktree that could not be read is not in it. */
  worktrees: Record<string, { inspection: WorktreeInspection; runtime: SessionRuntime }>;
  conflicts?: WorktreeConflictReport;
  failed?: "checkout" | "worktree";
};

const NOTHING: Reads = { worktrees: {} };

async function readCheckouts(ids: readonly string[]): Promise<Reads> {
  const [status, conflicts, rows] = await Promise.all([
    bridge.gitStatus().catch(() => null),
    bridge.worktreeConflicts().catch((): WorktreeConflictReport => ({ conflicts: [], incomplete: true })),
    Promise.all(ids.map((id) => Promise.all([bridge.inspectSessionWorktree(id), bridge.sessionRuntime(id)]).catch(() => null))),
  ]);
  const worktrees: Reads["worktrees"] = {};
  rows.forEach((row, index) => {
    if (row) worktrees[ids[index]] = { inspection: row[0], runtime: row[1] };
  });
  return {
    changed: !status || status.incomplete ? null : status.files.length,
    worktrees,
    conflicts,
    failed: !status ? "checkout" : rows.includes(null) ? "worktree" : undefined,
  };
}

export function useSourceControlPage(input: Input): ReactNode {
  const { enabled, workspace, sessions, activeRunIds, checkout, labels } = input;
  const [reads, setReads] = useState(NOTHING);
  const [revision, setRevision] = useState(0);
  const readAgain = () => setRevision((value) => value + 1);

  const listed = useMemo(
    () => sessions
      .filter((session) => sessionRuntime(session, workspace).kind === "worktree")
      .sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))
      .slice(0, WORKTREE_BOUND),
    [sessions, workspace],
  );
  // Another worktree, or a run that ended in one, is a reason to read; a new row object is not.
  const wanted = listed.map((session) => `${session.id} ${session.status}`).join("\n");

  useEffect(() => {
    if (!enabled) return;
    let left = false;
    const read = () => void readCheckouts(wanted ? wanted.split("\n").map((line) => line.split(" ")[0]) : []).then((next) => {
      if (!left) setReads(next);
    });
    read();
    window.addEventListener("focus", read);
    return () => {
      left = true;
      window.removeEventListener("focus", read);
    };
  }, [enabled, workspace, wanted, revision]);

  const worktrees = useMemo<ScmWorktree[]>(
    () => listed.map((session) => ({
      session,
      runtime: sessionRuntime(session, workspace, reads.worktrees[session.id]?.runtime),
      title: sessionUI(session).title,
      phase: sessionPhase(session.status, activeRunIds.has(session.id)),
    })),
    [listed, workspace, reads, activeRunIds],
  );
  const pending = useMemo(() => {
    const counts: Record<string, ScmPending> = {};
    for (const [id, { inspection }] of Object.entries(reads.worktrees)) {
      if (!inspection.incomplete) counts[id] = { ahead: inspection.unappliedCommits?.length ?? 0, dirty: inspection.dirtyFiles?.length ?? 0 };
    }
    return counts;
  }, [reads]);

  if (!enabled) return null;

  const chosen = worktrees.find((worktree) => worktree.session.id === checkout);
  const conflicts = (reads.conflicts?.conflicts ?? [])
    .filter(({ owners }) => owners.some((owner) => (chosen ? owner.sessionId === chosen.session.id : owner.kind === "local")))
    .map(({ path }) => path);
  const { onOpenFileInIde } = input;

  return (
    <section className="page scm-page" aria-label={labels.sourceControl}>
      <div className="page-split">
        <ScmCheckouts
          workspace={workspace}
          checkout={chosen ? checkout : "main"}
          worktrees={worktrees}
          pending={pending}
          changed={reads.changed}
          labels={labels}
          onSelect={input.onSelectCheckout}
        />
        <div className="page-body">
          {reads.failed && (
            <RegionBanner
              alert={reads.failed === "checkout"}
              text={reads.failed === "checkout" ? labels.scmCheckoutReadError : labels.scmWorktreeReadError}
              retry={{ label: labels.retry, run: readAgain }}
            />
          )}
          {reads.conflicts?.incomplete && !reads.failed && <ScmNote icon="unknown">{labels.worktreeConflictsIncomplete}</ScmNote>}
          {chosen ? (
            <ScmWorktreeView
              key={chosen.session.id}
              worktree={chosen}
              inspection={reads.worktrees[chosen.session.id]?.inspection}
              conflicts={conflicts}
              labels={labels}
              onOpenThread={input.onOpenThread}
              onCleanupWorktree={input.onCleanupWorktree}
              onChanged={readAgain}
              onOpenInIde={onOpenFileInIde && ((path, line) => onOpenFileInIde(chosen.session.id, path, line))}
            />
          ) : (
            <>
              <ScmConflicts paths={conflicts} labels={labels} />
              <ScmCheckoutView
                workspace={workspace}
                worktrees={graphOf(worktrees, reads)}
                // Every worktree forks off the project's branch: any of them names it.
                baseBranch={worktrees.find(({ runtime }) => runtime.base)?.runtime.base ?? ""}
                baseHead={Object.values(reads.worktrees).find(({ inspection }) => inspection.targetHead)?.inspection.targetHead}
                running={sessions.some((session) => activeRunIds.has(session.id) && sessionRuntime(session, workspace).kind !== "worktree")}
                labels={labels}
                onSelectCheckout={input.onSelectCheckout}
                onChanged={readAgain}
                onOpenInIde={onOpenFileInIde && ((path, line) => onOpenFileInIde(undefined, path, line))}
              />
            </>
          )}
        </div>
      </div>
    </section>
  );
}

function graphOf(worktrees: ScmWorktree[], reads: Reads): ScmGraphWorktree[] {
  return worktrees.map(({ session, runtime }) => {
    const inspection = reads.worktrees[session.id]?.inspection;
    return {
      sessionId: session.id,
      branch: runtime.branch || "",
      dirty: inspection?.dirtyFiles?.length ?? 0,
      commits: inspection?.unappliedCommits ?? [],
    };
  });
}
