import { Bot, CircleDot, ListChecks, ShieldCheck } from "lucide-react";
import { LumenIndicator } from "../primitives/LumenIndicator";
import type { WorkflowSummary } from "../../types";

type Props = {
  running: boolean;
  status: string;
  workflow?: WorkflowSummary | null;
  activeSubagents: number;
  /** The tool the run is in now (ThreadSignals' nowText), when the window's events say. */
  now?: string;
  labels: {
    plan: string;
    running: string;
    waiting: string;
    subagents: string;
  };
};

export function ThreadProgress({ running, status, workflow, activeSubagents, now, labels }: Props) {
  const waiting = status === "waiting_gate";
  const visible = running || waiting || Boolean(workflow && !workflow.terminal);
  if (!visible) return null;

  const title = workflow?.currentTitle || workflow?.currentAction || (waiting ? labels.waiting : labels.running);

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
      <div className="thread-progress-action">{title}</div>
      {(activeSubagents > 0 || (running && now)) && (
        <div className="thread-progress-meta">
          {running && now && <span className="thread-progress-now">{now}</span>}
          {activeSubagents > 0 && <span><Bot size={10} strokeWidth={1.7} aria-hidden /> {activeSubagents} {labels.subagents}</span>}
        </div>
      )}
    </section>
  );
}
