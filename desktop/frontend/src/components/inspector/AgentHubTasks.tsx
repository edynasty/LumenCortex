import { useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { HubAgent, HubTask, HubTaskSpec, WorkerMessage } from "../../lib/hub-types";
import { Button } from "../primitives/Button";

function deliveryLabel(message: WorkerMessage, labels: AppCopy): string {
  switch (message.delivery) {
    case "acked": return labels.hubDeliveryAcked;
    case "delivered": return labels.hubDeliveryDelivered;
    default: return labels.hubDeliveryQueued;
  }
}

/** The root's task DAG, its claims and the per-task worker, all from the Hub view. */
export function HubTasks({ tasks, agents, busy, disabled, labels, onStart, onSelectWorker, onOpenSession, onCancelWorker }: {
  tasks: HubTask[]; agents: HubAgent[]; busy: boolean; disabled: boolean; labels: AppCopy;
  onStart: (taskId: string) => void; onSelectWorker: (id: string) => void;
  onOpenSession: (id: string) => void; onCancelWorker: (id: string) => void;
}) {
  return <div className="hub-tasks" role="region" aria-label={labels.hubTasks}><table>
    <thead><tr><th>{labels.runtimeTask}</th><th>{labels.hubDependencies}</th><th>{labels.hubStateLabel}</th><th>{labels.runtimeDetails}</th></tr></thead>
    <tbody>{tasks.map(task => {
      const worker = agents.find(row => row.sessionId === task.workerId);
      return <tr key={task.id}><th scope="row"><code>{task.id}</code><div>{task.goal}</div></th>
        <td>{task.dependsOn?.join(", ") || "—"}</td>
        <td><strong>{task.state}</strong>
          <div>{worker?.model || task.agent}</div>
          {worker?.spend && <div>{labels.hubUsageLabel}: {worker.spend.totalTokens}</div>}
          {task.lease && <div>{labels.hubLeaseHolder}: {task.lease.holder}</div>}
          {task.error && <p>{task.error}</p>}
        </td>
        <td><div className="hub-actions">
          <Button size="sm" disabled={busy || disabled || task.state !== "ready" || !task.taskId} onClick={() => onStart(task.taskId!)}>{labels.hubStart}</Button>
          {task.workerId && <>
            <Button size="sm" onClick={() => onSelectWorker(task.workerId!)}>{labels.runtimeDetails}</Button>
            <Button size="sm" onClick={() => onOpenSession(task.workerId!)}>{labels.runtimeOpenThread}</Button>
            <Button size="sm" disabled={busy || !worker?.live} onClick={() => onCancelWorker(task.workerId!)}>{labels.agentDebugCancel}</Button>
          </>}
        </div></td></tr>;
    })}</tbody>
  </table></div>;
}

type PlanRow = HubTaskSpec & { dependencies: string };

/** The task-graph form, shown only while the root has no tasks yet. */
export function HubPlan({ plan, busy, labels, onPlan, onConfigure }: {
  plan: PlanRow[]; busy: boolean; labels: AppCopy;
  onPlan: (rows: PlanRow[]) => void; onConfigure: (rows: HubTaskSpec[]) => void;
}) {
  const [invalid, setInvalid] = useState("");
  const submit = (event: React.FormEvent) => {
    event.preventDefault();
    if (plan.some(task => !task.id.trim() || !task.goal.trim()) || new Set(plan.map(task => task.id)).size !== plan.length) {
      setInvalid(labels.hubInvalidPlan);
      return;
    }
    setInvalid("");
    onConfigure(plan.map(({ dependencies, ...task }) => ({ ...task, dependsOn: dependencies.split(",").map(value => value.trim()).filter(Boolean) })));
  };
  return <details><summary>{labels.hubPlan}</summary>
    <form onSubmit={submit}>
      {plan.map((task, index) => <fieldset className="hub-plan-row" key={index}>
        <label>ID<input value={task.id} maxLength={128} required onChange={event => onPlan(plan.map((row, i) => i === index ? { ...row, id: event.target.value } : row))} /></label>
        <label>{labels.hubGoal}<input value={task.goal} maxLength={16384} required onChange={event => onPlan(plan.map((row, i) => i === index ? { ...row, goal: event.target.value } : row))} /></label>
        <label>{labels.hubDependencies}<input value={task.dependencies} onChange={event => onPlan(plan.map((row, i) => i === index ? { ...row, dependencies: event.target.value } : row))} /></label>
        <Button size="sm" disabled={plan.length === 1 || busy} onClick={() => onPlan(plan.filter((_, i) => i !== index))}>{labels.notebookDelete}</Button>
      </fieldset>)}
      <div className="ri-debug-actions">
        <Button size="sm" disabled={busy || plan.length >= 100} onClick={() => onPlan([...plan, { id: `task-${plan.length + 1}`, goal: "", dependencies: "" }])}>{labels.hubAdd}</Button>
        <Button size="sm" type="submit" disabled={busy}>{labels.hubConfigure}</Button>
      </div>
      {invalid && <p role="alert" className="ri-error">{invalid}</p>}
    </form>
  </details>;
}

/** Worker messages with Core's push delivery state (queued -> delivered -> acked). */
export function HubMessages({ root, messages, agents, recipient, body, busy, labels, onRecipient, onBody, onSend }: {
  root: string; messages: WorkerMessage[]; agents: HubAgent[]; recipient: string; body: string; busy: boolean; labels: AppCopy;
  onRecipient: (value: string) => void; onBody: (value: string) => void; onSend: () => void;
}) {
  return <details><summary>{labels.hubMessages} ({messages.length})</summary>
    <p>{labels.hubMessageHint}</p>
    {!messages.length && <p>{labels.hubMessageEmpty}</p>}
    <ol className="hub-messages">{messages.map(message => <li key={message.seq}>
      <time>{new Date(message.createdAt).toLocaleTimeString()}</time>
      <code>{message.senderId} → {message.recipientId}</code>
      <span className={"hub-state " + (message.delivery ?? "queued")}>{deliveryLabel(message, labels)}</span>
      <pre>{message.withdrawn ? labels.notebookWithdrawn : message.body}</pre>
    </li>)}</ol>
    <form className="hub-message-form" onSubmit={event => { event.preventDefault(); onSend(); }}>
      <label>{labels.hubRecipient}<select value={recipient} required onChange={event => onRecipient(event.target.value)}>
        <option value="">{labels.hubRecipient}</option>
        {agents.filter(row => row.sessionId !== root).map(row => <option key={row.sessionId} value={row.sessionId}>{row.agent || row.sessionId}</option>)}
      </select></label>
      <label>{labels.hubBody}<textarea value={body} maxLength={8192} required onChange={event => onBody(event.target.value)} /></label>
      <Button type="submit" size="sm" disabled={busy || !recipient || !body.trim()}>{labels.hubSend}</Button>
    </form>
  </details>;
}