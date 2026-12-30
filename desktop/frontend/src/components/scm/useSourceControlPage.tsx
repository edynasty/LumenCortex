import { useEffect, useMemo, useState, type ReactNode } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { sessionPhase } from "../../lib/session-phase";
import { sessionRuntime } from "../../lib/session-runtime";
import { sessionUI } from "../../lib/session-ui";
import type { Session, SessionRuntime, WorktreeConflictReport, WorktreeInspection } from "../../types";
import { projectChangesSource, sessionChangesSource } from "../changes/useChanges";
import { CommitDrafts } from "../changes/CommitRow";
import { RegionBanner } from "../primitives/ContributionBoundary";
import { Icon } from "../primitives/Icon";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { DesktopSelect } from "../primitives/Select";
import type { WorktreeCleanupTarget } from "../worktree/WorktreeCleanupDialog";
import { GitLog } from "./GitLog";
import { gitProblem, GitReadError, type GitProblem } from "./GitReadError";
import { folderName, ScmCheckouts, worktreeName, type ScmPending, type ScmWorktree } from "./ScmCheckouts";
import { ScmCheckoutView } from "./ScmCheckoutView";
import { ScmConflicts, ScmNote } from "./ScmNote";
import { ScmWorktreeView } from "./ScmWorktreeView";
import { scmCopy } from "./scm-copy";
import "./scm.css";

const WORKTREE_BOUND = 30;

type Input = {
  enabled: boolean;
  workspace: string;
  sessions: Session[];
  activeRunIds: ReadonlySet<string>;
  checkout: string;
  labels: AppCopy;
  onSelectCheckout: (checkout: string) => void;
  onOpenFolder?: () => void;
  onOpenThread: (sessionId: string) => void;
  onCleanupWorktree: (target: WorktreeCleanupTarget) => void;
  onOpenFileInIde?: (sessionId: string | undefined, path: string, line?: number) => void;
};

type Reads = {
  changed?: number;
  worktrees: Record<string, { inspection: WorktreeInspection; runtime: SessionRuntime }>;
  conflicts?: WorktreeConflictReport;
  failed?: boolean;
};

async function readCheckouts(ids: string[], includeProject: boolean): Promise<Reads> {
  const [status, conflicts, rows] = await Promise.all([
    includeProject ? bridge.gitStatus().catch(() => undefined) : undefined,
    bridge.worktreeConflicts().catch((): WorktreeConflictReport => ({ conflicts: [], incomplete: true })),
    Promise.all(ids.map((id) => Promise.all([bridge.inspectSessionWorktree(id), bridge.sessionRuntime(id)]).catch(() => null))),
  ]);
  const worktrees: Reads["worktrees"] = {};
  rows.forEach((row, index) => {
    if (row) worktrees[ids[index]] = { inspection: row[0], runtime: row[1] };
  });
  return { changed: status?.incomplete ? undefined : status?.files.length, worktrees, conflicts, failed: rows.includes(null) };
}

export function useSourceControlPage(input: Input): ReactNode {
  return input.enabled ? <SourceControl key={input.workspace} {...input} /> : null;
}

function SourceControl(input: Input) {
  const { workspace, sessions, checkout, labels, onSelectCheckout } = input;
  const t = scmCopy(labels);
  const [view, setView] = useState<"review" | "log">("review");
  const listed = useMemo(() => sessions
    .filter((session) => sessionRuntime(session, workspace).kind === "worktree")
    .sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))
    .slice(0, WORKTREE_BOUND), [sessions, workspace]);
  const selected = listed.find((session) => session.id === checkout);
  const sessionId = selected?.id ?? "";
  const scope = `${sessionId}\0${selected?.runtime?.branch ?? ""}`;
  const log = view === "log";

  return (
    <section className="page scm-page" aria-label={labels.sourceControl}>
      <div className="page-tools scm-tools">
        <SegmentedControl<"review" | "log">
          ariaLabel={labels.sourceControl} value={view} onChange={setView}
          options={[
            { value: "review", label: <><Icon name="changes" size={14} />{t.review}</> },
            { value: "log", label: <><Icon name="history" size={14} />{t.log}</> },
          ]}
        />
        {log && (listed.length > 0 ? (
          <DesktopSelect className="scm-checkout-picker" ariaLabel={t.checkout} popoverPlacement="bottom"
            placeholder={t.checkout} value={sessionId || "main"} onChange={onSelectCheckout} showDescriptionInTrigger={false}
            options={[
              { value: "main", label: folderName(workspace) || labels.scmCheckout, description: labels.scmCheckout },
              ...listed.map((session) => ({ value: session.id, label: worktreeName(sessionRuntime(session, workspace), labels), description: sessionUI(session).title })),
            ]}
          />
        ) : <span className="scm-project" title={workspace}>{folderName(workspace)}</span>)}
      </div>
      <CommitDrafts scope={scope}>
        {log
          ? <GitLog key={scope} sessionId={sessionId} workspace={workspace} labels={labels} onOpenFolder={input.onOpenFolder} />
          : <Review key={scope} input={input} listed={listed} sessionId={sessionId} />}
      </CommitDrafts>
    </section>
  );
}

function Review({ input, listed, sessionId }: { input: Input; listed: Session[]; sessionId: string }) {
  const { workspace, sessions, labels, activeRunIds, onOpenFileInIde } = input;
  const [reads, setReads] = useState<Reads>({ worktrees: {} });
  const [revision, setRevision] = useState(0);
  const [problem, setProblem] = useState<GitProblem>();
  const [changed, setChanged] = useState<number>();
  const readAgain = () => setRevision((value) => value + 1);
  // The diff and the selected checkout share one status read. A failure belongs to the whole
  // checkout, not another banner above a second independent (possibly contradictory) result.
  const source = useMemo(() => {
    const endpoint = sessionId ? sessionChangesSource(sessionId) : projectChangesSource(workspace);
    let latest = 0;
    async function status() {
      const read = ++latest;
      try {
        const result = await endpoint.git.status();
        if (read === latest) setChanged(result.incomplete ? undefined : result.files.length);
        return result;
      } catch (error) {
        if (read === latest) {
          setChanged(undefined);
          setProblem(gitProblem(error));
        }
        throw error;
      }
    }
    return { ...endpoint, key: sessionId ? `${workspace}\0${sessionId}` : endpoint.key, git: { ...endpoint.git, status } };
  }, [sessionId, workspace]);

  // Another worktree, or a run that ended in one, is a reason to read; a new row object is not.
  const wanted = listed.map((session) => `${session.id} ${session.status}`).join("\n");
  useEffect(() => {
    let latest = 0;
    const ids = wanted ? wanted.split("\n").map((line) => line.split(" ")[0]) : [];
    const read = () => {
      const current = ++latest;
      void readCheckouts(ids, Boolean(sessionId)).then((next) => { if (current === latest) setReads(next); });
    };
    const focus = () => { setProblem(undefined); read(); };
    read();
    window.addEventListener("focus", focus);
    return () => { latest++; window.removeEventListener("focus", focus); };
  }, [sessionId, wanted, revision]);

  const worktrees: ScmWorktree[] = listed.map((session) => ({
    session, title: sessionUI(session).title,
    runtime: sessionRuntime(session, workspace, reads.worktrees[session.id]?.runtime),
    phase: sessionPhase(session.status, activeRunIds.has(session.id)),
  }));
  const pending: Record<string, ScmPending> = {};
  for (const [id, { inspection }] of Object.entries(reads.worktrees)) {
    if (!inspection.incomplete) pending[id] = { ahead: inspection.unappliedCommits?.length ?? 0, dirty: inspection.dirtyFiles?.length ?? 0 };
  }
  const chosen = worktrees.find((worktree) => worktree.session.id === sessionId);
  const conflicts = (reads.conflicts?.conflicts ?? [])
    .filter(({ owners }) => owners.some((owner) => chosen ? owner.sessionId === sessionId : owner.kind === "local"))
    .map(({ path }) => path);
  const failure = problem && (
    <GitReadError problem={problem} workspace={chosen ? undefined : workspace} labels={labels}
      message={chosen ? scmCopy(labels).readWorktreeError : labels.scmCheckoutReadError}
      onOpenFolder={input.onOpenFolder} onRetry={() => { setProblem(undefined); readAgain(); }} />
  );
  if (failure && !worktrees.length) return failure;
  const open = onOpenFileInIde && ((path: string, line?: number) => onOpenFileInIde(sessionId || undefined, path, line));
  return (
    <div className="page-split">
      <ScmCheckouts workspace={workspace} checkout={sessionId || "main"} worktrees={worktrees} pending={pending}
        changed={chosen ? reads.changed : changed} labels={labels} onSelect={input.onSelectCheckout} />
      <div className="page-body">
        {failure || <>
          {reads.failed && <RegionBanner text={labels.scmWorktreeReadError} retry={{ label: labels.retry, run: readAgain }} />}
          {reads.conflicts?.incomplete && !reads.failed && <ScmNote icon="unknown">{labels.worktreeConflictsIncomplete}</ScmNote>}
          {chosen ? (
            <ScmWorktreeView source={source} worktree={chosen} inspection={reads.worktrees[sessionId]?.inspection}
              conflicts={conflicts} labels={labels} onOpenThread={input.onOpenThread} onCleanupWorktree={input.onCleanupWorktree}
              onChanged={readAgain} onOpenInIde={open} />
          ) : <>
            <ScmConflicts paths={conflicts} labels={labels} />
            <ScmCheckoutView source={source} workspace={workspace}
              worktrees={worktrees.map(({ session, runtime }) => ({
                sessionId: session.id, branch: runtime.branch || "", dirty: pending[session.id]?.dirty ?? 0,
                commits: reads.worktrees[session.id]?.inspection.unappliedCommits ?? [],
              }))}
              baseBranch={worktrees.find(({ runtime }) => runtime.base)?.runtime.base ?? ""}
              baseHead={Object.values(reads.worktrees).find(({ inspection }) => inspection.targetHead)?.inspection.targetHead}
              running={sessions.some((session) => activeRunIds.has(session.id) && sessionRuntime(session, workspace).kind !== "worktree")}
              labels={labels} onSelectCheckout={input.onSelectCheckout} onChanged={readAgain} onOpenInIde={open} />
          </>}
        </>}
      </div>
    </div>
  );
}
