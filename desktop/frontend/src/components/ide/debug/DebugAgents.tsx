/*
 * Run and Debug's "Agents" part (module-4-debug DESIGN §3.13): the Agents of this project held at a
 * boundary, under the program debugger, so the IDE shows both kinds of debugging in one place. A row
 * says who, where and why; choosing it opens the conversation's timeline in Agents, where the run is
 * moved on. The part is absent while no Agent is held.
 */
import type { AppCopy } from "../../../lib/i18n/app-copy";
import { pausePlan } from "../../../lib/agent-pause-points";
import { sessionUI } from "../../../lib/session-ui";
import type { Session } from "../../../types";
import { Icon } from "../../primitives/Icon";
import { boundaryWord, pauseReasonWord } from "../../timeline/agent-debug-copy";
import { fill } from "../../timeline/timeline-copy";
import { DebugSection } from "./DebugSection";
import { usePausedAgents, type PausedAgent } from "./usePausedAgents";

/** The project's runs in progress and its conversations, from the workspace's state. */
export type DebugAgentRuns = { activeRunIds: ReadonlySet<string>; sessions: readonly Session[] };

type Props = {
  runs: DebugAgentRuns;
  labels: AppCopy;
  onOpenTimeline: (sessionId: string) => void;
};

export function DebugAgents({ runs, labels, onOpenTimeline }: Props) {
  const agents = usePausedAgents(runs.activeRunIds);
  if (agents.length === 0) return null;
  const title = (id: string) => {
    const session = runs.sessions.find((item) => item.id === id);
    return session ? sessionUI(session).title : "";
  };
  return (
    <DebugSection title={labels.rdAgents} count={agents.length}>
      <ul className="rd-agents">
        {agents.map((agent) => {
          const own = title(agent.sessionId);
          const name = own || agent.agent || agent.sessionId.slice(0, 8);
          const root = agent.sessionId === agent.root ? "" : title(agent.root);
          return (
            <li key={agent.sessionId}>
              <button type="button" className="rd-agent" title={labels.rdAgentOpen} onClick={() => onOpenTimeline(agent.root)}>
                <Icon name="paused" size={13} className="rd-agent-glyph" />
                <span className="rd-agent-text">
                  <span className="rd-agent-name">
                    {name}
                    {root ? <span className="rd-agent-in">{fill(labels.rdAgentIn, { title: root })}</span> : null}
                  </span>
                  <span className="rd-agent-where">{where(agent, labels)}</span>
                </span>
              </button>
            </li>
          );
        })}
      </ul>
    </DebugSection>
  );
}

/** "Before a tool call · read_file · step 2 · Reason: …", in the timeline's words (§2.4). */
function where(agent: PausedAgent, labels: AppCopy): string {
  const reason = pauseReasonWord(agent.reason, pausePlan(agent.sessionId).points, labels);
  return [
    agent.boundary ? boundaryWord(agent.boundary, labels) : labels.tlHubPaused,
    agent.tool,
    agent.step ? fill(labels.tlStep, { n: agent.step }) : "",
    reason ? fill(labels.dbgReason, { reason }) : "",
  ].filter(Boolean).join(" · ");
}
