import { useContext, useEffect, useState } from "react";
import { useLiveAnswer } from "../../app/hooks/useLiveReply";
import { formatByteSize } from "../../lib/omp-import";
import { shortCount, type RunUsage } from "../../lib/thread-signals";
import type { SubagentNode } from "../../types";
import { AnchoredPopover } from "../primitives/AnchoredPopover";
import { Icon } from "../primitives/Icon";
import { LumenIndicator } from "../primitives/LumenIndicator";
import { ThreadCopyContext } from "./thread-copy";
import { CallWords } from "./WorkLog";
import type { WorkCall } from "./work-log";

export type RunLineLabels = { running: string; planSubagents: string; planSubagentsOpen: string; planSubagentUnnamed: string };

type Props = {
  sessionId: string;
  /** The answer being written, if any. */
  attempt?: number;
  /** The call the run is in; the log shows it from when it is done. */
  call?: Pick<WorkCall, "tool" | "target" | "moreTargets">;
  /** The workflow's step the run is on. */
  step?: string;
  startedAt?: number;
  usage?: RunUsage;
  subagents: readonly SubagentNode[];
  onOpenSubagent?: (sessionId: string) => void;
  /** An answer or a thought is on screen above and says itself what happens. */
  speaking?: boolean;
  labels: RunLineLabels;
};

/** The end of a thread at work: what the run does now, for how long, and at what cost. The one place that says it runs. */
export function RunLine({ sessionId, attempt, call, step, startedAt, usage, subagents, onOpenSubagent, speaking = false, labels }: Props) {
  const words = useContext(ThreadCopyContext);
  const answer = useLiveAnswer(sessionId, attempt);
  const writing = answer?.tool ? answer : undefined;
  const silent = speaking || Boolean(answer && (answer.text || answer.thought));
  return (
    <div className="run-line" role="group" aria-label={labels.running}>
      <span className="log-mark"><LumenIndicator size={13} /></span>
      {step && <span className="run-step" title={step}>{step}</span>}
      {call ? <CallWords call={call} live />
        : writing ? <><CallWords call={{ tool: writing.tool, target: "", moreTargets: 0 }} live /><span className="log-more">{words.writingCall(formatByteSize(writing.toolBytes))}</span></>
        : !silent && <span className="is-live-text">{words.working}</span>}
      <span className="run-facts">
        {subagents.length > 0 && <Subagents nodes={subagents} onOpen={onOpenSubagent} labels={labels} />}
        {startedAt !== undefined && <Elapsed since={startedAt} />}
        {usage && usage.tokens > 0 && <span>{words.tokens(shortCount(usage.tokens))}</span>}
      </span>
    </div>
  );
}

function Elapsed({ since }: { since: number }) {
  const words = useContext(ThreadCopyContext);
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  return <span>{words.time(Math.max(0, now - since))}</span>;
}

/** The active subagents' count opens a short list of them, each a jump to its thread (INN-05). */
function Subagents({ nodes, onOpen, labels }: { nodes: readonly SubagentNode[]; onOpen?: (sessionId: string) => void; labels: RunLineLabels }) {
  const [open, setOpen] = useState(false);
  const count = `${nodes.length} ${labels.planSubagents}`;
  if (!onOpen) return <span>{count}</span>;
  return (
    <span className="popover-anchor">
      <button type="button" className="thread-inline-action" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Icon name="subagent" size={12} />{count}
      </button>
      <AnchoredPopover open={open} onClose={() => setOpen(false)} placement="above-end" label={labels.planSubagentsOpen} className="menu thread-agents-menu">
        <div role="menu" aria-label={labels.planSubagentsOpen}>
          {nodes.map((node) => {
            const name = node.goal.trim() || labels.planSubagentUnnamed;
            return (
              <button key={node.sessionId} type="button" role="menuitem" className="menu-item" title={name} onClick={() => { setOpen(false); onOpen(node.sessionId); }}>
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
  );
}
