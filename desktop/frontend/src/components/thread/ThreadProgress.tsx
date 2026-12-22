import { useState } from "react";
import { Bot, CircleDot, ListChecks, ShieldCheck } from "lucide-react";
import { AnchoredPopover } from "../primitives/AnchoredPopover";
import { LumenIndicator } from "../primitives/LumenIndicator";
import type { SubagentNode, WorkflowSummary } from "../../types";

type Props = {
  running: boolean;
  status: string;
  workflow?: WorkflowSummary | null;
  /** The thread's subagents Core reports active. */
  subagents: readonly SubagentNode[];
  /** Opens a subagent's own thread (INN-05); absent where the thread cannot open another. */
  onOpenSubagent?: (sessionId: string) => void;
  /** The tool the run is in now (ThreadSignals' nowText), when the window's events say. */
  now?: string;
  labels: {
    plan: string;
    running: string;
    waiting: string;
    subagents: string;
    /** The quick-jump list's name and a row's action. */
    subagentsOpen: string;
    subagentUnnamed: string;
  };
};

/**
 * The run's progress card. The state word says running or waiting once; the line under it is what the
 * run is doing (the workflow's step, else the tool it is in), never the state word again (CP-F12). The
 * active subagents' count opens a short list of them, each a jump to its thread (INN-05), so several
 * agents can be watched without the Timeline.
 */
export function ThreadProgress({ running, status, workflow, subagents, onOpenSubagent, now, labels }: Props) {
  const [listOpen, setListOpen] = useState(false);
  const waiting = status === "waiting_gate";
  const visible = running || waiting || Boolean(workflow && !workflow.terminal);
  if (!visible) return null;

  const step = workflow?.currentTitle || workflow?.currentAction;
  const title = step || (running ? now : undefined);
  const nowInMeta = Boolean(step && running && now);
  const count = subagents.length;
  const countText = `${count} ${labels.subagents}`;

  return (
    <section className={"thread-progress " + (waiting ? "waiting" : running ? "running" : "")}>
      <div className="thread-progress-head">
        <span>
          {waiting
            ? <ShieldCheck size={13} strokeWidth={1.8} aria-hidden />
            : <ListChecks size={13} strokeWidth={1.7} aria-hidden />}
          <strong>{labels.plan}</strong>
        </span>
        <span className="thread-progress-state">
          {waiting ? <CircleDot size={10} strokeWidth={1.8} aria-hidden /> : <LumenIndicator size={12} />}
          {waiting ? labels.waiting : labels.running}
        </span>
      </div>
      {title ? <div className={`thread-progress-action${step ? "" : " thread-progress-now"}`}>{title}</div> : null}
      {(count > 0 || nowInMeta) && (
        <div className="thread-progress-meta">
          {nowInMeta && <span className="thread-progress-now">{now}</span>}
          {count > 0 && !onOpenSubagent && <span><Bot size={10} strokeWidth={1.7} aria-hidden /> {countText}</span>}
          {count > 0 && onOpenSubagent && (
            <span className="popover-anchor">
              <button
                type="button"
                className="thread-progress-agents"
                aria-haspopup="menu"
                aria-expanded={listOpen}
                onClick={() => setListOpen((open) => !open)}
              >
                <Bot size={10} strokeWidth={1.7} aria-hidden /> {countText}
              </button>
              <AnchoredPopover open={listOpen} onClose={() => setListOpen(false)} label={labels.subagentsOpen} className="menu thread-agents-menu">
                <div role="menu" aria-label={labels.subagentsOpen}>
                  {subagents.map((node) => {
                    const name = node.goal.trim() || labels.subagentUnnamed;
                    return (
                      <button
                        key={node.sessionId}
                        type="button"
                        role="menuitem"
                        className="menu-item"
                        title={name}
                        onClick={() => { setListOpen(false); onOpenSubagent(node.sessionId); }}
                      >
                        <LumenIndicator size={12} />
                        <span className="menu-item-body">
                          <span className="thread-agents-goal">{name}</span>
                          {node.agent ? <span className="menu-item-sub">{node.agent}</span> : null}
                        </span>
                      </button>
                    );
                  })}
                </div>
              </AnchoredPopover>
            </span>
          )}
        </div>
      )}
    </section>
  );
}
