import { useState, type FormEvent } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { HubAgent, HubTask, HubTaskSpec } from "../../lib/hub-types";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { agentName } from "./TimelineAgents";
import { clockTime, taskState } from "./timeline-copy";

type TaskProps = {
  task: HubTask;
  agents: HubAgent[];
  busy: boolean;
  labels: AppCopy;
  onStart: (taskId: string) => void;
  onCancelWorker: (sessionId: string) => void;
  onSelectAgent: (sessionId: string) => void;
  /** Core's answer to the last worker Stop, and the last action's error, shown where the action is. */
  stopNotice?: { tone: "info" | "danger"; text: string } | null;
  error?: string;
};

/** One task of the Hub's DAG (module-2-agents DESIGN §14.7): its goal, state, dependencies, worker and lease. */
export function TaskDetail({ task, agents, busy, labels, onStart, onCancelWorker, onSelectAgent, stopNotice, error }: TaskProps) {
  if (task.withheld) return <div className="tl-detail-body"><h3><code>{task.id}</code></h3><p role="status">{labels.tlContentWithheld}</p></div>;
  const state = taskState(task.state, labels);
  const worker = agents.find((row) => row.sessionId === task.workerId);
  return (
    <div className="tl-detail-body">
      <header className="tl-detail-head">
        <Icon name={state.icon} size={13} className={`status-glyph ${state.tone}`} />
        <h3><code>{task.id}</code></h3>
        <span className={`tl-state-word status-glyph ${state.tone}`}>{state.word}</span>
      </header>
      <p className="tl-goal">{task.goal}</p>
      <dl className="tl-facts">
        <div><dt>{labels.tlTaskDeps}</dt><dd>{task.dependsOn?.length ? task.dependsOn.join(", ") : "—"}</dd></div>
        <div>
          <dt>{labels.tlTaskWorker}</dt>
          <dd>{task.workerId ? (
            <button type="button" className="tl-link" onClick={() => onSelectAgent(task.workerId!)}>{agentName(worker, task.workerId)}</button>
          ) : task.agent || "—"}</dd>
        </div>
        {task.lease && <div><dt>{labels.hubLeaseHolder}</dt><dd>{task.lease.holder} · {clockTime(task.lease.expiresAt)}{task.lease.expired ? ` · ${labels.hubLeaseExpired}` : ""}</dd></div>}
        {task.verification && <div><dt>{labels.tlTaskVerification}</dt><dd>{task.verification}</dd></div>}
      </dl>
      {task.error && <p className="tl-error" role="alert">{task.error}</p>}
      {stopNotice && (
        <p className={stopNotice.tone === "danger" ? "tl-error" : "tl-notice"} role={stopNotice.tone === "danger" ? "alert" : "status"}>{stopNotice.text}</p>
      )}
      {error && <p className="tl-error" role="alert">{error}</p>}
      <div className="tl-actions">
        <Button
          size="sm"
          disabled={busy || task.state !== "ready" || !task.taskId}
          title={task.state !== "ready" ? labels.tlTaskNotReady : undefined}
          icon={<Icon name="run" size={13} />}
          onClick={() => onStart(task.taskId!)}
        >{labels.hubStart}</Button>
        {task.workerId && (
          <Button size="sm" disabled={busy || !worker?.live} icon={<Icon name="stop" size={13} />} onClick={() => onCancelWorker(task.workerId!)}>{labels.tlCancelWorker}</Button>
        )}
      </div>
    </div>
  );
}

type PlanRow = { id: string; goal: string; dependencies: string };

/** The task-graph form, while the root has no tasks: IDs unique and non-empty before it is sent. */
export function PlanForm({ busy, labels, onConfigure }: { busy: boolean; labels: AppCopy; onConfigure: (rows: HubTaskSpec[]) => Promise<boolean> }) {
  const [rows, setRows] = useState<PlanRow[]>([{ id: "task-1", goal: "", dependencies: "" }]);
  const [invalid, setInvalid] = useState("");
  const edit = (index: number, patch: Partial<PlanRow>) => setRows((current) => current.map((row, i) => (i === index ? { ...row, ...patch } : row)));
  const submit = (event: FormEvent) => {
    event.preventDefault();
    const ids = rows.map((row) => row.id.trim());
    if (rows.some((row) => !row.id.trim() || !row.goal.trim()) || new Set(ids).size !== rows.length) {
      setInvalid(labels.hubInvalidPlan);
      return;
    }
    setInvalid("");
    void onConfigure(rows.map((row) => ({
      id: row.id.trim(),
      goal: row.goal.trim(),
      dependsOn: row.dependencies.split(",").map((value) => value.trim()).filter(Boolean),
    })));
  };
  return (
    <div className="tl-detail-body">
      <header className="tl-detail-head">
        <Icon name="plan" size={13} />
        <h3>{labels.tlPlanTasks}</h3>
      </header>
      <p className="tl-hint">{labels.hubEmpty}</p>
      <form className="tl-plan-form" onSubmit={submit}>
        {rows.map((row, index) => (
          <fieldset key={index} className="tl-plan-row">
            <label>ID<input value={row.id} maxLength={128} required onChange={(event) => edit(index, { id: event.target.value })} /></label>
            <label>{labels.hubGoal}<input value={row.goal} maxLength={16384} required onChange={(event) => edit(index, { goal: event.target.value })} /></label>
            <label>{labels.hubDependencies}<input value={row.dependencies} onChange={(event) => edit(index, { dependencies: event.target.value })} /></label>
            <IconButton
              size="sm"
              label={labels.tlRemoveTask}
              icon={<Icon name="close" size={12} />}
              disabled={rows.length === 1 || busy}
              onClick={() => setRows((current) => current.filter((_, i) => i !== index))}
            />
          </fieldset>
        ))}
        {invalid && <p className="tl-error" role="alert">{invalid}</p>}
        <div className="tl-actions">
          <Button size="sm" disabled={busy || rows.length >= 100} icon={<Icon name="plus" size={13} />} onClick={() => setRows((current) => [...current, { id: `task-${current.length + 1}`, goal: "", dependencies: "" }])}>{labels.hubAdd}</Button>
          <Button size="sm" variant="primary" type="submit" disabled={busy}>{labels.hubConfigure}</Button>
        </div>
      </form>
    </div>
  );
}
