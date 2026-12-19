import type { CSSProperties } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { HubAgent, HubTask } from "../../lib/hub-types";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { LumenIndicator } from "../primitives/LumenIndicator";
import { fill } from "../../lib/i18n/fill";
import { hubState, taskState } from "./timeline-copy";

const MAX_TREE_ROWS = 200;

/* The agent tree in Core's order: each agent's parent names its branch, and an unknown parent (a root of
   another tree) starts a top-level row. The walk is bounded so a pathological tree cannot blow up the
   pane. */
export function treeRows(agents: HubAgent[]): Array<{ agent: HubAgent; depth: number }> {
  const known = new Set(agents.map((agent) => agent.sessionId));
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

export function agentName(agent: HubAgent | undefined, fallback: string): string {
  return agent?.agent || agent?.role || agent?.sessionId || fallback;
}

/** A Hub state's glyph: the activity ring while running, the state's icon otherwise. */
export function HubStateMark({ state, labels }: { state: string; labels: AppCopy }) {
  const mark = hubState(state, labels);
  return mark.icon === "ring" ? <LumenIndicator size={13} /> : <Icon name={mark.icon} size={13} className={`status-glyph ${mark.tone}`} />;
}

type TasksProps = {
  tasks: HubTask[];
  selected: string;
  labels: AppCopy;
  onSelect: (taskId: string) => void;
  onPlan: () => void;
};

/** The root's task DAG as rows; with no tasks, the one way to plan them. */
export function TimelineTaskList({ tasks, selected, labels, onSelect, onPlan }: TasksProps) {
  const done = tasks.filter((task) => task.state === "completed").length;
  return (
    <section className="tl-tasks" aria-label={labels.tlTasks}>
      <div className="section-label">
        {labels.tlTasks}
        {tasks.length > 0 && <span className="section-count">{fill(labels.tlTasksDone, { done, n: tasks.length })}</span>}
      </div>
      {tasks.length === 0 ? (
        <button type="button" className={`tl-side-row tl-plan${selected === "plan" ? " is-selected" : ""}`} onClick={onPlan}>
          <Icon name="plan" size={13} />
          <span className="tl-side-name">{labels.tlPlanTasks}</span>
        </button>
      ) : tasks.map((task) => {
        const state = taskState(task.state, labels);
        const name = task.withheld ? `${task.id} · ${labels.tlContentWithheld}` : task.goal || task.id;
        return (
          <button
            key={task.id}
            type="button"
            className={`tl-side-row${selected === task.id ? " is-selected" : ""}`}
            aria-pressed={selected === task.id}
            title={task.withheld ? name : `${task.id} · ${task.goal} · ${state.word}`}
            onClick={() => onSelect(task.id)}
          >
            <Icon name={state.icon} size={13} className={`status-glyph ${state.tone}`} />
            {/* The goal is what a person reads; the unit id is in the tooltip and the task's detail. */}
            <span className="tl-side-name"><span className="tl-side-text">{name}</span></span>
            {!task.withheld && <span className="tl-side-state">{state.word}</span>}
          </button>
        );
      })}
    </section>
  );
}

type Props = {
  agents: HubAgent[];
  tasks: HubTask[];
  /** The agent whose events and detail are shown. */
  agent: string;
  /** The selected task id ("plan" for the planning form), or "". */
  task: string;
  streamLive: boolean;
  streamEnd: string;
  streamExhausted?: boolean;
  error: string;
  labels: AppCopy;
  onSelectAgent: (sessionId: string) => void;
  onSelectTask: (taskId: string) => void;
  onPlan: () => void;
  onRefresh: () => void;
  onReconnect?: () => void;
};

/** The wide layout's left column (DESIGN §14.8): the Hub's agent tree, then its tasks. */
export function TimelineAgents({ agents, tasks, agent, task, streamLive, streamEnd, streamExhausted, error, labels, onSelectAgent, onSelectTask, onPlan, onRefresh, onReconnect }: Props) {
  return (
    <nav className="tl-side" aria-label={labels.hubAgents}>
      <div className="tl-side-head">
        <span className="tl-side-title">{labels.hubAgents}</span>
        <span className={`tl-stream${streamLive ? " is-live" : ""}`}>{streamLive ? labels.hubLive : labels.tlPolling}</span>
        <IconButton size="sm" label={labels.runtimeRefresh} icon={<Icon name="refresh" size={13} />} onClick={onRefresh} />
      </div>
      {!streamLive && streamEnd && (
        <div className="tl-side-note">
          <span>{streamEnd}</span>
          {streamExhausted && onReconnect && (
            <Button size="sm" variant="ghost" onClick={onReconnect}>{labels.hubStreamReconnect}</Button>
          )}
        </div>
      )}
      {error && <p className="tl-side-note is-bad" role="alert">{error}</p>}
      <div className="tl-side-scroll">
        {agents.length === 0 && !error && <p className="tl-side-note">{labels.hubNoAgents}</p>}
        {treeRows(agents).map(({ agent: row, depth }) => {
          const state = hubState(row.state, labels);
          return (
            <button
              key={row.sessionId}
              type="button"
              className={`tl-side-row tl-agent${row.sessionId === agent && !task ? " is-selected" : ""}${row.sessionId === agent ? " is-current" : ""}`}
              style={{ "--tl-depth": depth } as CSSProperties}
              aria-pressed={row.sessionId === agent}
              title={[agentName(row, row.sessionId), state.word, row.currentTool?.name].filter(Boolean).join(" · ")}
              onClick={() => onSelectAgent(row.sessionId)}
            >
              <HubStateMark state={row.state} labels={labels} />
              <span className="tl-side-name">
                <span className="tl-side-text">{agentName(row, row.sessionId)}</span>
                {row.currentTool?.name && <small>{row.currentTool.name}</small>}
              </span>
              <span className="tl-side-state">{state.word}</span>
            </button>
          );
        })}
        {agents.length > 0 && <TimelineTaskList tasks={tasks} selected={task} labels={labels} onSelect={onSelectTask} onPlan={onPlan} />}
      </div>
    </nav>
  );
}
