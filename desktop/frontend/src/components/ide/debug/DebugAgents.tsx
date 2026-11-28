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
  const sessionOf = (id: string) => runs.sessions.find((item) => item.id === id);
  const title = (id: string) => {
    const session = sessionOf(id);
    return session ? sessionUI(session).title : "";
  };
  // A sub-agent's own session carries its spawn goal as its title, which is a sentence, not a name: the
  // catalog agent names who it is (§3.13). A conversation (a run's root) keeps its title.
  const parentOf = (id: string) => {
    const session = sessionOf(id);
    return session ? sessionUI(session).parentSessionId : undefined;
  };
  // The conversation a held agent belongs to: the top of its branch. A view of the agent's own run has
  // no branch above it, but its session's spawn names the parent, and that parent names the conversation.
  // Following the spawn chain also keeps the row right when a sub-agent's own view answered first.
  const conversationOf = (agent: PausedAgent) => {
    let top = agent.root;
    for (let step = 0; step < 32; step++) {
      const parent = parentOf(top);
      if (!parent || parent === top) break;
      top = parent;
    }
    return top;
  };
  return (
    <DebugSection title={labels.rdAgents} count={agents.length}>
      <ul className="rd-agents">
        {agents.map((agent) => {
          const own = parentOf(agent.sessionId) ? "" : title(agent.sessionId);
          const name = own || agent.agent || title(agent.sessionId) || agent.sessionId.slice(0, 8);
          const conversation = conversationOf(agent);
          const inTitle = conversation === agent.sessionId ? "" : title(conversation) || conversation.slice(0, 8);
          const place = where(agent, labels);
          return (
            <li key={agent.sessionId}>
              <button
                type="button"
                className="rd-agent"
                title={labels.rdAgentOpen}
                // The two lines are words a screen reader must not run together ("reviewerin…"), a title
                // cut short at the side bar's width is still spoken in full, and the glyph (hidden from
                // assistive technology) says "paused" in words (§3.13: never by colour or shape alone).
                aria-label={[[name, inTitle ? fill(labels.rdAgentIn, { title: inTitle }) : ""].filter(Boolean).join(" "), labels.tlHubPaused, place].filter(Boolean).join(" · ")}
                onClick={() => onOpenTimeline(conversation)}
              >
                <Icon name="paused" size={13} className="rd-agent-glyph" />
                <span className="rd-agent-text">
                  <span className="rd-agent-name" title={[name, inTitle].filter(Boolean).join(" · ")}>
                    {name}
                    {inTitle ? <span className="rd-agent-in">{" "}{fill(labels.rdAgentIn, { title: inTitle })}</span> : null}
                  </span>
                  <span className="rd-agent-where">{place}</span>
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
