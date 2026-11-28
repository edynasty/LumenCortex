/*
 * The call stack (module-4-debug DESIGN §3.6): grouped by thread when there is more than one, the
 * stopped thread open. A frame inside the checkout opens its file at the line; one outside it (a
 * system library, `dyld`start`) is greyed and only names its full path in the tooltip.
 */
import { useState } from "react";
import type { AppCopy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugFrame } from "../../../lib/program-debug-types";
import { Icon } from "../../primitives/Icon";
import { inCheckout } from "./debug-model";
import type { DebugInspection } from "./useDebugInspection";

type Props = {
  inspection: DebugInspection;
  root: string;
  stoppedThread?: number;
  labels: AppCopy;
  onOpenFrame: (path: string, line: number) => void;
};

function frameLocation(frame: ProgramDebugFrame): string {
  const file = frame.source.name || frame.source.path?.split("/").pop() || "";
  return file ? `${file}:${frame.line}` : "";
}

export function DebugStack({ inspection, root, stoppedThread, labels, onOpenFrame }: Props) {
  const { view, readable } = inspection;
  const [collapsed, setCollapsed] = useState<ReadonlySet<number>>(new Set());
  if (!view.threads.length) return <p className="rd-empty">{readable ? labels.rdReading : labels.rdNotPaused}</p>;
  const many = view.threads.length > 1;
  const pick = (threadId: number, frame: ProgramDebugFrame) => {
    inspection.openFrame(threadId, frame.id);
    const path = inCheckout(root, frame.source.path);
    if (path) onOpenFrame(path, frame.line);
  };

  return (
    <div className={`rd-stack${view.frozen ? " is-frozen" : ""}`} aria-busy={view.frozen && readable}>
      {view.frozen ? <p className="rd-empty">{readable ? labels.rdReading : labels.rdRunningFrozen}</p> : null}
      {view.threads.map((thread) => {
        const frames = collapsed.has(thread.id) ? undefined : view.frames[thread.id];
        const open = Boolean(frames);
        const toggle = () => {
          const next = new Set(collapsed);
          if (open) next.add(thread.id);
          else {
            next.delete(thread.id);
            if (!view.frames[thread.id]) inspection.openThread(thread.id);
          }
          setCollapsed(next);
        };
        return (
          <div key={thread.id} className="rd-thread" role="group" aria-label={thread.name}>
            {many ? (
              <button
                type="button"
                className="rd-thread-head"
                aria-expanded={open}
                disabled={!readable && !view.frames[thread.id]}
                onClick={toggle}
              >
                <Icon name={open ? "collapse" : "expand"} size={12} className="rd-section-chevron" />
                <span className="rd-thread-name">{thread.name}</span>
                {thread.id === stoppedThread ? <span className="rd-thread-tag">{labels.rdStateStopped}</span> : null}
              </button>
            ) : null}
            {frames ? (
              <ul className="rd-frames" role="list">
                {frames.map((frame, index) => {
                  const path = inCheckout(root, frame.source.path);
                  const selected = view.threadId === thread.id && view.frameId === frame.id;
                  const location = frameLocation(frame);
                  return (
                    <li key={`${frame.id}-${index}`}>
                      <button
                        type="button"
                        className={`rd-frame${selected ? " is-selected" : ""}${path ? "" : " is-outside"}`}
                        aria-current={selected ? "true" : undefined}
                        disabled={!readable}
                        title={frame.source.path ? `${frame.source.path}:${frame.line}` : frame.name}
                        onClick={() => pick(thread.id, frame)}
                      >
                        <span className="rd-frame-name">{frame.name}</span>
                        {location ? <span className="rd-frame-where">{location}</span> : null}
                      </button>
                    </li>
                  );
                })}
                {view.moreFrames[thread.id] ? (
                  <li>
                    <button type="button" className="rd-more" disabled={!readable} onClick={() => inspection.openThread(thread.id, true)}>
                      {labels.rdMoreFrames}
                    </button>
                  </li>
                ) : null}
              </ul>
            ) : null}
          </div>
        );
      })}
    </div>
  );
}
