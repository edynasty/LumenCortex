/*
 * The Source Control page's controller (contract for the integrator): returns the sidebar
 * body and the main view for route.kind === "scm". The sidebar lists the project checkout
 * (change count from Core) and every worktree session with its branch, status and pending
 * counts; the content is the project checkout or one worktree. All data is Core's — the
 * per-worktree inspection, the project git status, and (inside the views) the review state.
 * Loading is lazy (only while the route is active) and re-queries after every mutation.
 */
import { useEffect, useMemo, useState, type ReactNode } from "react";
import type { Session } from "../../types";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { bridge } from "../../lib/bridge";
import { sessionRuntime } from "../../lib/session-runtime";
import { sessionUI } from "../../lib/session-ui";
import { ScmSidebar, type ScmWorktreeRow } from "./ScmSidebar";
import { ScmCheckoutView } from "./ScmCheckoutView";
import { ScmWorktreeView } from "./ScmWorktreeView";
import type { ScmGraphWorktree } from "./ScmBranchGraph";
import type { WorktreeCleanupTarget } from "../worktree/WorktreeCleanupDialog";
import type { SessionRuntime, WorktreeInspection } from "../../types";
import "./scm.css";

/** Worktree sessions shown; the session list itself is already bounded by the workspace. */
const WORKTREE_BOUND = 30;

export function useSourceControlPage(input: {
  enabled: boolean;
  workspace: string;
  sessions: Session[];
  checkout: "main" | string;
  labels: AppCopy;
  locale: Locale;
  onSelectCheckout: (checkout: "main" | string) => void;
  onOpenThread: (sessionId: string) => void;
  onCleanupWorktree: (target: WorktreeCleanupTarget) => void;
}): { sidebar: ReactNode; content: ReactNode } {
  const { enabled, workspace, sessions, checkout, labels, onSelectCheckout, onOpenThread, onCleanupWorktree } = input;

  const [mainCount, setMainCount] = useState<number | null | undefined>(undefined);
  const [inspections, setInspections] = useState<Record<string, WorktreeInspection>>({});
  // Each worktree's checkout as Core names it (GetSessionRuntime): the path and base its row does not carry.
  const [resolved, setResolved] = useState<Record<string, SessionRuntime>>({});
  const [revision, setRevision] = useState(0);
  const [readError, setReadError] = useState<"worktree" | "checkout" | "">("");

  const worktreeSessions = useMemo(
    () => sessions
      .filter((session) => sessionRuntime(session, workspace).kind === "worktree")
      .sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))
      .slice(0, WORKTREE_BOUND),
    [sessions, workspace],
  );
  const worktrees = useMemo<ScmWorktreeRow[]>(
    () => worktreeSessions.map((session) => ({
      session,
      runtime: sessionRuntime(session, workspace, resolved[session.id]),
      title: sessionUI(session).title,
    })),
    [worktreeSessions, workspace, resolved],
  );

  // The worktree ids on screen; changes when a session moves in or out of a worktree.
  const worktreeRevision = useMemo(() => worktreeSessions.map((session) => session.id).join("|"), [worktreeSessions]);

  useEffect(() => {
    if (!enabled) return;
    let cancelled = false;
    setReadError("");
    void (async () => {
      try {
        const [status, rows] = await Promise.all([
          bridge.gitStatus(),
          Promise.all(
            worktreeSessions.map((session) =>
              Promise.all([bridge.inspectSessionWorktree(session.id), bridge.sessionRuntime(session.id)]).then(
                ([inspection, runtime]): [string, WorktreeInspection, SessionRuntime] | null => [session.id, inspection, runtime],
                (): [string, WorktreeInspection, SessionRuntime] | null => null,
              ),
            ),
          ),
        ]);
        if (cancelled) return;
        setMainCount(status.files.length);
        const next: Record<string, WorktreeInspection> = {};
        const nextRuntimes: Record<string, SessionRuntime> = {};
        let failed = false;
        rows.forEach((row) => {
          if (row) {
            next[row[0]] = row[1];
            nextRuntimes[row[0]] = row[2];
          } else failed = true;
        });
        const drop = <T,>(current: Record<string, T>, added: Record<string, T>) => {
          const merged = { ...current, ...added };
          rows.forEach((row, index) => {
            if (!row) delete merged[worktreeSessions[index].id];
          });
          return merged;
        };
        setInspections((current) => drop(current, next));
        setResolved((current) => drop(current, nextRuntimes));
        if (failed) setReadError("worktree");
      } catch {
        if (cancelled) return;
        // A failed read leaves no count to show; a stale one would read as current.
        setMainCount(null);
        setReadError("checkout");
      }
    })();
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- refetch follows page enablement, the worktree set, and the explicit revision only
  }, [enabled, worktreeRevision, revision]);

  const counts = useMemo(() => {
    if (Object.keys(inspections).length === 0) return undefined;
    const map: Record<string, { ahead: number; dirty: number }> = {};
    worktrees.forEach((row) => {
      const inspection = inspections[row.session.id];
      if (inspection) {
        map[row.session.id] = {
          ahead: inspection.unappliedCommits?.length ?? 0,
          dirty: inspection.dirtyFiles?.length ?? 0,
        };
      }
    });
    return map;
  }, [inspections, worktrees]);

  const graphWorktrees = useMemo<ScmGraphWorktree[]>(
    () => worktrees.map((row) => {
      const inspection = inspections[row.session.id];
      return {
        sessionId: row.session.id,
        branch: row.runtime.branch || row.runtime.path || "",
        dirty: inspection?.dirtyFiles?.length ?? 0,
        commits: inspection?.unappliedCommits ?? [],
      };
    }),
    [worktrees, inspections],
  );

  // The base branch and HEAD the worktrees fork from: the first worktree that names one.
  const base = useMemo(() => {
    for (const row of worktrees) {
      if (row.runtime.kind !== "worktree") continue;
      return {
        branch: row.runtime.base || "",
        head: inspections[row.session.id]?.targetHead,
      };
    }
    return { branch: "", head: undefined };
  }, [worktrees, inspections]);

  const selected = worktrees.find((row) => row.session.id === checkout);
  const withReadWarning = (content: ReactNode): ReactNode => (
    <div className="scm-page-content">
      {readError && (
        <div className="scm-read-warning" role="status">
          <span>{readError === "worktree" ? labels.scmWorktreeReadError : labels.scmCheckoutReadError}</span>
          <button type="button" onClick={() => setRevision((value) => value + 1)}>{labels.retry}</button>
        </div>
      )}
      {content}
    </div>
  );

  const sidebar = (
    <ScmSidebar
      workspace={workspace}
      checkout={checkout}
      worktrees={worktrees}
      counts={counts}
      mainCount={mainCount}
      labels={labels}
      onSelectCheckout={onSelectCheckout}
    />
  );

  if (!enabled) return { sidebar, content: null };

  if (selected) {
    return {
      sidebar,
      content: withReadWarning(
        <ScmWorktreeView
          key={selected.session.id}
          session={selected.session}
          runtime={selected.runtime}
          inspection={inspections[selected.session.id] ?? null}
          labels={labels}
          onOpenThread={onOpenThread}
          onCleanupWorktree={onCleanupWorktree}
          onApplied={() => setRevision((value) => value + 1)}
        />,
      ),
    };
  }

  return {
    sidebar,
    content: withReadWarning(
      <ScmCheckoutView
        workspace={workspace}
        worktrees={graphWorktrees}
        baseBranch={base.branch}
        baseHead={base.head}
        changeCount={mainCount}
        revision={revision}
        labels={labels}
        onSelectCheckout={onSelectCheckout}
      />,
    ),
  };
}
