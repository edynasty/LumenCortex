/*
 * One worktree in Source Control: its changes, and the commits that wait to reach the project. What can
 * be done here is what the runtime allows: apply them, open the thread that works in it, remove it. A
 * borrowed worktree and one an agent works in are read-only.
 */
import { useMemo, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { copyText } from "../../lib/clipboard";
import { presentError } from "../../lib/error-presentation";
import type { WorktreeInspection } from "../../types";
import { ChangesPanel } from "../changes/ChangesPanel";
import { sessionChangesSource } from "../changes/useChanges";
import { ContextMenu } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { useWorktreeHandoff } from "../review/useWorktreeHandoff";
import { WorktreeHandoffCard } from "../review/WorktreeHandoffCard";
import { PhaseMark } from "../sessions/PhaseMark";
import type { WorktreeCleanupTarget } from "../worktree/WorktreeCleanupDialog";
import { commitParts } from "./commits";
import { worktreeName, type ScmWorktree } from "./ScmCheckouts";
import { ScmHead } from "./ScmHead";
import { ScmConflicts, ScmNote } from "./ScmNote";

type Props = {
  worktree: ScmWorktree;
  /** Core's report on the worktree; absent until it is read, or when it could not be. */
  inspection?: WorktreeInspection;
  /** Files another checkout changed too. */
  conflicts: readonly string[];
  labels: AppCopy;
  onOpenThread: (sessionId: string) => void;
  onCleanupWorktree: (target: WorktreeCleanupTarget) => void;
  /** After an action here changed the worktree or the project. */
  onChanged: () => void;
  onOpenInIde?: (path: string, line?: number) => void;
};

function CommitList({ commits, labels }: { commits: readonly string[]; labels: AppCopy }) {
  if (commits.length === 0) return <p className="scm-none">{labels.scmNoCommits}</p>;
  return (
    <ol className="scm-commits">
      {commits.map((commit) => {
        const { sha, message } = commitParts(commit);
        return (
          <li key={commit}>
            <Icon name="commit" size={14} />
            <span className="scm-commit-message" title={message}>{message || sha}</span>
            <code>{sha}</code>
          </li>
        );
      })}
    </ol>
  );
}

export function ScmWorktreeView({ worktree, inspection, conflicts, labels, onOpenThread, onCleanupWorktree, onChanged, onOpenInIde }: Props) {
  const { session, runtime, title, phase } = worktree;
  const [tab, setTab] = useState<"changes" | "commits">("changes");
  const [menu, setMenu] = useState<{ x: number; y: number; endX: number; endY: number } | null>(null);
  const [revision, setRevision] = useState(0);
  const running = phase === "running" || phase === "elsewhere";
  const borrowed = inspection?.role === "borrower";
  const commits = inspection?.unappliedCommits ?? [];
  const path = inspection?.path || runtime.path;
  const source = useMemo(() => sessionChangesSource(session.id), [session.id]);

  const changed = () => {
    setRevision((value) => value + 1);
    onChanged();
  };
  const handoff = useWorktreeHandoff({
    sessionId: session.id,
    runtimeKind: "worktree",
    revision,
    agentRunning: running,
    appliedLabel: labels.handoffApplied,
    onAfterApply: async () => changed(),
  });
  const failure = handoff.applyError || handoff.readError;

  return (
    <>
      <ScmHead
        icon="worktree"
        name={worktreeName(runtime, labels)}
        detail={
          <button type="button" className="scm-thread" title={labels.scmOpenThread} onClick={() => onOpenThread(session.id)}>
            <PhaseMark phase={phase} size={12} />
            <span>{title}</span>
          </button>
        }
      >
        <SegmentedControl<"changes" | "commits">
          size="sm"
          ariaLabel={worktreeName(runtime, labels)}
          value={tab}
          onChange={setTab}
          options={[
            { value: "changes", label: labels.scmTabChanges },
            { value: "commits", label: <>{labels.scmTabCommits}{commits.length > 0 && <span className="seg-count">{commits.length}</span>}</> },
          ]}
        />
        <IconButton
          label={labels.scmMore}
          icon={<Icon name="more" size={14} />}
          aria-haspopup="menu"
          aria-expanded={menu !== null}
          onClick={(event) => {
            const box = event.currentTarget.getBoundingClientRect();
            setMenu({ x: box.left, y: box.bottom + 4, endX: box.right, endY: box.top - 4 });
          }}
        />
      </ScmHead>
      <ContextMenu
        open={menu !== null}
        at={menu ?? { x: 0, y: 0 }}
        label={labels.scmMore}
        onClose={() => setMenu(null)}
        items={[
          { id: "open", label: labels.scmOpenThread, icon: "discussion", run: () => onOpenThread(session.id) },
          ...(path ? [{ id: "path", label: labels.copyPath, icon: "copy" as const, run: () => void copyText(path) }] : []),
          { kind: "separator" },
          {
            id: "remove", label: labels.scmRemoveWorktree, icon: "delete", danger: true, disabled: running,
            detail: running ? labels.worktreeBusyHint : undefined,
            run: () => onCleanupWorktree({ mode: "remove", sessionId: session.id, checkoutIdentity: inspection?.checkoutIdentity }),
          },
        ]}
      />

      {borrowed && <ScmNote icon="readOnly">{labels.scmBorrowerNote}</ScmNote>}
      {inspection?.role === "uncertain" && <ScmNote icon="unknown">{labels.wtUncertain}</ScmNote>}
      <ScmConflicts paths={conflicts} labels={labels} />
      <WorktreeHandoffCard
        plan={handoff.plan}
        loading={handoff.loading}
        running={running}
        busy={handoff.busy}
        notice={handoff.notice}
        borrowed={borrowed}
        error={failure ? presentError(labels, failure) : undefined}
        labels={labels}
        onRefresh={() => void handoff.refresh()}
        onApply={handoff.apply}
      />

      {tab === "changes"
        ? <ChangesPanel variant="page" source={source} running={running} readOnly={borrowed || running} labels={labels} onChanged={changed} onOpenInIde={onOpenInIde} />
        : <div className="scm-scroll"><CommitList commits={commits} labels={labels} /></div>}
    </>
  );
}
