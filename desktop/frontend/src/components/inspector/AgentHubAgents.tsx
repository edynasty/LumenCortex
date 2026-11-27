import type { HubAgent } from "../../lib/hub-types";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Icon } from "../primitives/Icon";

const MAX_TREE_ROWS = 200;

/* The agent tree in Core's order: each agent's parent names its branch, and an unknown parent (a root of
   another tree) starts a top-level row. The walk is bounded so a pathological tree cannot blow up the
   pane. */
export function treeRows(agents: HubAgent[]): Array<{ agent: HubAgent; depth: number }> {
  const known = new Set(agents.map(agent => agent.sessionId));
  const children = new Map<string, HubAgent[]>();
  for (const agent of agents) {
    const parent = agent.parentSessionId && known.has(agent.parentSessionId) ? agent.parentSessionId : "";
    const siblings = children.get(parent);
    if (siblings) siblings.push(agent);
    else children.set(parent, [agent]);
  }
  const rows: Array<{ agent: HubAgent; depth: number }> = [];
  const walk = (parent: string, depth: number) => {
    for (const agent of children.get(parent) ?? []) {
      if (rows.length >= MAX_TREE_ROWS) return;
      rows.push({ agent, depth });
      walk(agent.sessionId, depth + 1);
    }
  };
  walk("", 0);
  return rows;
}

export function stateIcon(state: string): "run" | "stop" | "interrupted" | "failed" | "done" | "idle" | "gate" {
  switch (state) {
    case "running": return "run";
    case "pause_requested":
    case "paused": return "interrupted";
    case "cancelling": return "stop";
    case "completed": return "done";
    case "failed": return "failed";
    case "waiting_gate": return "gate";
    default: return "idle";
  }
}

/** The selectable agent list. One row per agent of Core's tree, indented by depth. */
export function HubAgentList({ agents, selected, labels, onSelect }: {
  agents: HubAgent[]; selected: string; labels: AppCopy; onSelect: (id: string) => void;
}) {
  if (!agents.length) return <p>{labels.hubNoAgents}</p>;
  return <div className="hub-agents" role="region" aria-label={labels.hubAgents}>
    <ul className="hub-agent-tree">
      {treeRows(agents).map(({ agent, depth }) => <li key={agent.sessionId} style={{ "--hub-depth": depth } as React.CSSProperties}>
        <button className="hub-agent" aria-pressed={agent.sessionId === selected} onClick={() => onSelect(agent.sessionId)}>
          <Icon name={stateIcon(agent.state)} size={13} />
          <span className="hub-agent-copy">
            <strong>{agent.agent || agent.role || agent.sessionId}</strong>
            <small>{[agent.state, agent.model, agent.currentTool?.name || agent.boundary?.event].filter(Boolean).join(" · ")}</small>
          </span>
          <span className="hub-agent-meta">
            {agent.spend ? <span>{agent.spend.totalTokens}</span> : null}
            {agent.holdings?.length ? <span>{agent.holdings.length}L</span> : null}
          </span>
        </button>
      </li>)}
    </ul>
  </div>;
}

/** One agent's projected state: exactly the fields Core's HubAgent carries, nothing derived. */
export function HubAgentFacts({ agent, labels }: { agent: HubAgent; labels: AppCopy }) {
  return <dl className="hub-facts">
    <div><dt>{labels.hubStateLabel}</dt><dd>{agent.state}{agent.retryOf ? ` · retry ${agent.retryOf}` : ""}</dd></div>
    <div><dt>{labels.hubBoundaryLabel}</dt><dd>{agent.boundary?.event || "—"}{agent.boundary?.step ? ` · ${agent.boundary.step}` : ""}</dd></div>
    <div><dt>{labels.hubToolLabel}</dt><dd>{agent.currentTool?.name || "—"}</dd></div>
    <div><dt>{labels.hubModelLabel}</dt><dd>{agent.model || labels.runtimeUnknown}</dd></div>
    <div><dt>{labels.hubUsageLabel}</dt><dd>{agent.spend ? `${agent.spend.totalTokens} (${agent.spend.requests})` : labels.runtimeUnknown}</dd></div>
    <div><dt>{labels.hubStartedLabel}</dt><dd>{agent.startedAt ? new Date(agent.startedAt).toLocaleTimeString() : "—"}</dd></div>
    <div><dt>{labels.hubRevisionLabel}</dt><dd>{agent.revision}</dd></div>
    <div><dt>{labels.hubJobs}</dt><dd>{agent.jobs?.length ?? 0}</dd></div>
    <div><dt>{labels.hubDebugSessions}</dt><dd>{agent.debug?.length ?? 0}</dd></div>
    <div><dt>{labels.hubKernels}</dt><dd>{agent.eval?.length ?? 0}</dd></div>
  </dl>;
}