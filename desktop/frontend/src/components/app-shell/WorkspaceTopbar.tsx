/* Navigation, thread context and page actions in the toolbar's main segment (right of the rail + sidebar lead). */
import { useState, type ReactNode } from "react";
import type { WorkspaceRoute } from "../../app/workspace-route";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { sessionUI } from "../../lib/session-ui";
import type { Session, SessionRuntime } from "../../types";
import { AnchoredPopover } from "../primitives/AnchoredPopover";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { SegmentedControl } from "../primitives/SegmentedControl";
import type { ShellSize } from "./AppShell";

type Props = {
  route: WorkspaceRoute;
  size: ShellSize;
  current?: Session;
  parent?: Session;
  runtime: SessionRuntime;
  running: boolean;
  busy: boolean;
  inspectorAvailable: boolean;
  inspectorOpen: boolean;
  terminalOpen: boolean;
  labels: AppCopy;
  onSetRoute: (route: WorkspaceRoute) => void;
  onCleanupWorktree: () => void;
  onCancelAgent: () => void;
  onStartAgent: () => void;
  onOpenPalette: () => void;
  onToggleInspector: () => void;
  onToggleTerminal: () => void;
  canGoBack: boolean;
  canGoForward: boolean;
  onBack: () => void;
  onForward: () => void;
};

function WorktreePill({ runtime, running, busy, labels, onOpenScm, onCleanup }: {
  runtime: SessionRuntime;
  running: boolean;
  busy: boolean;
  labels: AppCopy;
  onOpenScm: () => void;
  onCleanup: () => void;
}) {
  const [open, setOpen] = useState(false);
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
            <span>{runtime.base ? `${labels.worktreeBase} ${runtime.base} · ` : ""}{runtime.path}</span>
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

export function WorkspaceTopbar({
  route,
  size,
  current,
  parent,
  runtime,
  running,
  busy,
  inspectorAvailable,
  inspectorOpen,
  terminalOpen,
  labels,
  onSetRoute,
  onCleanupWorktree,
  onCancelAgent,
  onStartAgent,
  onOpenPalette,
  onToggleInspector,
  onToggleTerminal,
  canGoBack,
  canGoForward,
  onBack,
  onForward,
}: Props) {
  const { compact, narrow } = size;
  const threadRoute = (route.kind === "thread" || route.kind === "review") && current;

  // The tab carries the page or thread title; the toolbar adds only what the tab does not show.
  let title: ReactNode = null;
  if (threadRoute) {
    title = (
      <>
        {parent && (
          <>
            <button type="button" className="toolbar-crumb no-drag" title={labels.backToParent} onClick={() => onSetRoute({ kind: "thread", sessionId: parent.id })}>
              {compact ? <Icon name="back" size={14} /> : <span>{sessionUI(parent).title}</span>}
            </button>
            {!compact && <Icon name="expand" size={13} className="toolbar-crumb-sep" />}
          </>
        )}
        {!compact && (
          <WorktreePill
            runtime={runtime}
            running={running}
            busy={busy}
            labels={labels}
            onOpenScm={() => onSetRoute({ kind: "scm", checkout: current.id })}
            onCleanup={onCleanupWorktree}
          />
        )}
      </>
    );
  }

  const startable = threadRoute && !running && (current.status === "created" || current.status === "interrupted");
  const startLabel = current?.status === "interrupted" ? labels.resume : labels.start;

  return (
    <div className="toolbar-main">
      <div className="toolbar-nav no-drag">
        <IconButton
          icon={<Icon name="back" />}
          label={labels.navBack}
          aria-disabled={!canGoBack}
          className={canGoBack ? "" : "is-inert"}
          onClick={() => {
            if (canGoBack) onBack();
          }}
        />
        <IconButton
          icon={<Icon name="forward" />}
          label={labels.navForward}
          aria-disabled={!canGoForward}
          className={canGoForward ? "" : "is-inert"}
          onClick={() => {
            if (canGoForward) onForward();
          }}
        />
      </div>
      <div className="toolbar-title">{title}</div>
      {threadRoute && (
        <div className="toolbar-actions no-drag">
          {running && (
            <Button size="sm" variant="secondary" icon={<Icon name="stop" size={13} />} disabled={busy} onClick={onCancelAgent} aria-label={narrow ? labels.stop : undefined} title={labels.stop}>
              {!narrow && labels.stop}
            </Button>
          )}
          {startable && (
            <Button size="sm" variant="secondary" icon={<Icon name="send" size={13} />} disabled={busy} onClick={onStartAgent} aria-label={narrow ? startLabel : undefined} title={startLabel}>
              {!narrow && startLabel}
            </Button>
          )}
          <SegmentedControl
            size="sm"
            ariaLabel={labels.threadView}
            value={route.kind === "review" ? "changes" : "conversation"}
            onChange={(view) => onSetRoute(view === "changes" ? { kind: "review", sessionId: current.id } : { kind: "thread", sessionId: current.id })}
            options={[
              { value: "conversation", title: labels.conversationView, label: narrow ? <Icon name="discussion" size={14} /> : labels.conversationView },
              { value: "changes", title: labels.changesView, label: narrow ? <Icon name="changes" size={14} /> : labels.changesView },
            ]}
          />
        </div>
      )}
      <div className="toolbar-actions no-drag">
        <IconButton icon={<Icon name="search" />} label={`${labels.commandPalette} ⌘K`} aria-keyshortcuts="Meta+K Control+K" onClick={onOpenPalette} />
        <IconButton icon={<Icon name="shell" />} label={`${labels.terminalToggle} ⌃\``} active={terminalOpen} aria-keyshortcuts="Control+Backquote" onClick={onToggleTerminal} />
        {inspectorAvailable && (
          <IconButton icon={<Icon name="panel" />} label={`${labels.inspector} ⌘I`} active={inspectorOpen} aria-keyshortcuts="Meta+I Control+I" onClick={onToggleInspector} />
        )}
      </div>
    </div>
  );
}
