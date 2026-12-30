/* The page bar: the row at the top of a thread's page. Left: the parent crumb and the runtime. Right: Stop or Start and the Conversation / Changes / Timeline (/ Notebook) switch. Other tabs have no page bar. */
import { useState } from "react";
import { isExternal } from "../../app/hooks/useHarness";
import { shownThreadView, type ThreadView, type WorkspaceRoute } from "../../app/workspace-route";
import { useExecutionEnabled } from "../../lib/execution-capability";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { sessionUI, isChildSession } from "../../lib/session-ui";
import type { Session, SessionRuntimeView } from "../../types";
import { AnchoredPopover } from "../primitives/AnchoredPopover";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { SegmentedControl } from "../primitives/SegmentedControl";
import type { ShellSize } from "./AppShell";

type Props = {
  route: WorkspaceRoute;
  size: ShellSize;
  current: Session;
  parent?: Session;
  runtime: SessionRuntimeView;
  running: boolean;
  busy: boolean;
  labels: AppCopy;
  onSetRoute: (route: WorkspaceRoute) => void;
  onCleanupWorktree: () => void;
  onCancelAgent: () => void;
  onStartAgent: () => void;
  /** The project's open generation: whether the Notebook view exists is read per generation. */
  workspaceGeneration?: number;
};

function WorktreePill({ runtime, running, busy, labels, onOpenScm, onCleanup }: {
  runtime: SessionRuntimeView;
  running: boolean;
  busy: boolean;
  labels: AppCopy;
  onOpenScm: () => void;
  onCleanup: () => void;
}) {
  const [open, setOpen] = useState(false);
  if (runtime.kind === "unknown") {
    return (
      <span className="wt-pill is-static">
        <Icon name="unknown" size={13} />
        <span className="wt-branch">{labels.runtimeUnknown}</span>
      </span>
    );
  }
  if (runtime.kind !== "worktree") {
    return (
      <span className="wt-pill is-static" title={runtime.path}>
        <Icon name="local" size={13} />
        <span className="wt-branch">{labels.localRuntime}</span>
      </span>
    );
  }
  return (
    <div className="wt-pill-wrap is-chip popover-anchor no-drag">
      <button type="button" className="wt-pill" aria-haspopup="dialog" aria-expanded={open} onClick={() => setOpen(!open)} title={runtime.path}>
        <Icon name="worktree" size={13} />
        <span className="wt-branch">{runtime.branch || labels.worktreeRuntime}</span>
      </button>
      <AnchoredPopover open={open} onClose={() => setOpen(false)} label={labels.worktreeRuntime} className="wt-pop">
        <div className="wt-pop-head">
          <Icon name="worktree" size={16} />
          <div>
            <strong>{runtime.branch || labels.worktreeRuntime}</strong>
            <span>{runtime.base ? `${labels.worktreeBase} ${runtime.base}${runtime.path ? " · " : ""}` : ""}{runtime.path ?? ""}</span>
          </div>
        </div>
        <p className="wt-pop-note">{labels.worktreeRuntimeDescription}</p>
        <div className="wt-pop-actions">
          <Button size="sm" icon={<Icon name="changes" size={14} />} onClick={() => { setOpen(false); onOpenScm(); }}>{labels.openInSourceControl}</Button>
          {!running && (
            <Button size="sm" variant="ghost" icon={<Icon name="delete" size={14} />} disabled={busy} onClick={() => { setOpen(false); onCleanup(); }}>
              {labels.cleanupWorktree}
            </Button>
          )}
          {running && <p className="wt-pop-hint">{labels.worktreeBusyHint}</p>}
        </div>
      </AnchoredPopover>
    </div>
  );
}

export function PageBar({ route, size, current, parent, runtime, running, busy, labels, onSetRoute, onCleanupWorktree, onCancelAgent, onStartAgent, workspaceGeneration }: Props) {
  const { compact, narrow } = size;
  const executionEnabled = useExecutionEnabled(workspaceGeneration);
  // A child is not started here: Core refuses a plain Start of it (HB-D08); its parent's task starts it.
  const external = isExternal(current);
  const view = external && route.kind === "thread" && route.view !== "changes" ? "conversation" : shownThreadView(route, executionEnabled);
  // The conversation already has a Stop button and a runtime label. Keep the worktree actions accessible.
  const showRuntime = !compact && (view !== "conversation" || runtime.kind === "worktree");
  const startable = !external && !running && !isChildSession(current) && (current.status === "created" || current.status === "interrupted");
  const startLabel = current.status === "interrupted" ? labels.resume : labels.start;
  return (
    <div className="page-bar">
      <div className="page-bar-lead">
        {parent && (
          <>
            <button type="button" className="toolbar-crumb no-drag" title={labels.backToParent} onClick={() => onSetRoute({ kind: "thread", sessionId: parent.id })}>
              {compact ? <Icon name="back" size={14} /> : <span>{sessionUI(parent).title}</span>}
            </button>
            {showRuntime && <Icon name="expand" size={13} className="toolbar-crumb-sep" />}
          </>
        )}
        {showRuntime && (
          <WorktreePill
            runtime={runtime}
            running={running}
            busy={busy}
            labels={labels}
            onOpenScm={() => onSetRoute({ kind: "scm", checkout: current.id })}
            onCleanup={onCleanupWorktree}
          />
        )}
        {!isChildSession(current) && (
          <button type="button" className="toolbar-crumb no-drag" title={labels.toMuseGoal} aria-label={labels.toMuseGoal}
            onClick={() => onSetRoute({ kind: "muse", initialObjective: current.goal })}>
            <Icon name="subagent" size={14} />
            {!narrow && <span>{labels.toMuseGoal}</span>}
          </button>
        )}
      </div>
      <div className="page-bar-actions no-drag">
        {running && view !== "conversation" && (
          <Button size="sm" variant="secondary" icon={<Icon name="stop" size={13} />} disabled={busy} onClick={onCancelAgent} aria-label={narrow ? labels.stop : undefined} title={labels.stop}>
            {!narrow && labels.stop}
          </Button>
        )}
        {startable && (
          <Button size="sm" variant="secondary" icon={<Icon name="send" size={13} />} disabled={busy} onClick={onStartAgent} aria-label={narrow ? startLabel : undefined} title={startLabel}>
            {!narrow && startLabel}
          </Button>
        )}
        <SegmentedControl<ThreadView>
          size="sm"
          ariaLabel={labels.threadView}
          value={view}
          onChange={(view) => onSetRoute({ kind: "thread", sessionId: current.id, view })}
          options={[
            { value: "conversation", title: labels.conversationView, label: narrow ? <Icon name="discussion" size={14} /> : labels.conversationView },
            { value: "changes", title: labels.changesView, label: narrow ? <Icon name="changes" size={14} /> : labels.changesView },
            ...(!external ? [{ value: "timeline" as const, title: labels.timelineView, label: narrow ? <Icon name="timeline" size={14} /> : labels.timelineView }] : []),
            // Only while Core's execution runtimes are on (DESIGN §15.1): no switch to a view that cannot run.
            ...(executionEnabled && !external
              ? [{ value: "notebook" as const, title: labels.notebookView, label: narrow ? <Icon name="notebook" size={14} /> : labels.notebookView }]
              : []),
          ]}
        />
      </div>
    </div>
  );
}
