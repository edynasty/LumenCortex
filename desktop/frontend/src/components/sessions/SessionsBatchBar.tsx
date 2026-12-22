/*
 * All Sessions' batch bar (module-2-agents DESIGN §3.8): it takes the page bar's place while sessions are
 * selected. The three-state box selects every row shown; the actions are the session menu's words.
 */
import { useLayoutEffect, useRef } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import type { BatchKind } from "./sessions-selection";
import type { SessionsBatch } from "./useSessionsBatch";

type BoxProps = {
  state: "none" | "some" | "all";
  label: string;
  className?: string;
  /** The rows' boxes stay out of the Tab order: 500 rows would be 500 more stops (DESIGN §3.8). */
  tabIndex?: number;
  /** The click behind the change, for its ⇧. */
  onChange: (event: MouseEvent | Event) => void;
};

/** A native checkbox whose "some" is the platform's mixed state (VoiceOver reads "mixed"). */
export function SelectionBox({ state, label, className = "", tabIndex, onChange }: BoxProps) {
  const ref = useRef<HTMLInputElement>(null);
  useLayoutEffect(() => {
    if (ref.current) ref.current.indeterminate = state === "some";
  }, [state]);
  return (
    <input
      ref={ref}
      type="checkbox"
      className={`sessions-check ${className}`.trim()}
      checked={state === "all"}
      aria-label={label}
      tabIndex={tabIndex}
      // React fires a checkbox's change from its click, so the native event carries the modifier keys.
      onChange={(event) => onChange(event.nativeEvent)}
    />
  );
}

export function batchLabel(kind: BatchKind, labels: AppCopy): string {
  switch (kind) {
    case "pin": return labels.pinThread;
    case "unpin": return labels.unpinThread;
    case "archive": return labels.archiveThread;
    case "unarchive": return labels.restoreThread;
  }
}

export function SessionsBatchBar({ batch, labels }: { batch: SessionsBatch; labels: AppCopy }) {
  const { running } = batch;
  return (
    // Focusable for the same reason as the list (SessionsList): a press on one of these buttons (no
    // tabindex) leaves the focus here in WKWebView, so Esc and ⌘A still reach the bar.
    <div className="page-bar sessions-bar sessions-batch" role="group" aria-label={labels.sessionsBatchBar} tabIndex={-1} onKeyDown={batch.onKeyDown}>
      <div className="page-bar-lead">
        <span className="sessions-batch-box"><SelectionBox state={batch.state} label={labels.sessionsSelectAll} onChange={batch.toggleAll} /></span>
        <span className="sessions-batch-count">
          {running ? labels.sessionsBatchProgress(running.kind, running.done, running.total) : labels.sessionsSelected(batch.count)}
        </span>
      </div>
      <div className="page-bar-actions">
        {batch.actions.map((kind) => (
          <Button
            key={kind}
            variant="ghost"
            size="sm"
            aria-disabled={running ? true : undefined}
            onClick={() => {
              if (!running) batch.run(kind);
            }}
          >
            {batchLabel(kind, labels)}
          </Button>
        ))}
        <span className="sessions-batch-sep" aria-hidden="true" />
        <Button
          variant="ghost"
          size="sm"
          className="sessions-batch-clear"
          icon={<Icon name="close" size={13} />}
          aria-label={labels.sessionsBatchClear}
          title={labels.sessionsBatchClear}
          onClick={batch.clear}
        >
          <span className="sessions-batch-clear-text">{labels.sessionsBatchClear}</span>
        </Button>
      </div>
    </div>
  );
}
