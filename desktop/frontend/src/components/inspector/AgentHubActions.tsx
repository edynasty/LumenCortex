import type { AppCopy } from "../../lib/i18n/app-copy";
import type { HubAgent, HubTaskLease } from "../../lib/hub-types";
import type { RuntimeEvent } from "../../types";
import { Button } from "../primitives/Button";

export type SteerRow = { commandId: string; text: string; status: "queued" | "applied" };

/** Pause / resume / cancel / retry. Each is one Hub command carrying the revision the view was read at. */
export function HubAgentControls({ agent, busy, labels, onCommand }: {
  agent: HubAgent; busy: boolean; labels: AppCopy;
  onCommand: (verb: "pause" | "resume" | "cancel" | "retry") => void;
}) {
  const active = agent.live;
  const paused = agent.state === "paused" || agent.state === "pause_requested";
  return <div className="ri-debug-actions hub-controls">
    <Button size="sm" disabled={busy || !active || paused} onClick={() => onCommand("pause")}>{labels.hubPause}</Button>
    <Button size="sm" disabled={busy || !paused} onClick={() => onCommand("resume")}>{labels.hubResume}</Button>
    <Button size="sm" disabled={busy || !active} onClick={() => onCommand("cancel")}>{labels.hubCancel}</Button>
    <Button size="sm" disabled={busy || active} onClick={() => onCommand("retry")}>{labels.hubRetry}</Button>
  </div>;
}

/** Free-text steer. The status of each instruction comes from agent.steer.queued / .applied. */
export function HubSteer({ draft, rows, busy, labels, onDraft, onSend }: {
  draft: string; rows: SteerRow[]; busy: boolean; labels: AppCopy;
  onDraft: (value: string) => void; onSend: () => void;
}) {
  return <>
    <form className="hub-inline-form" onSubmit={event => { event.preventDefault(); onSend(); }}>
      <label>{labels.hubSteer}<textarea value={draft} maxLength={4096} placeholder={labels.hubSteerPlaceholder} onChange={event => onDraft(event.target.value)} /></label>
      <Button size="sm" type="submit" disabled={busy || !draft.trim()}>{labels.hubSteerSend}</Button>
    </form>
    <p className="hub-hint">{labels.hubSteerHint}</p>
    {rows.length ? <ol className="hub-steers">{rows.map(row => <li key={row.commandId}>
      <span className={"hub-state " + row.status}>{row.status === "applied" ? labels.hubSteerApplied : labels.hubSteerQueued}</span>
      <span>{row.text}</span>
    </li>)}</ol> : <p className="tp-pane-muted">{labels.hubSteerEmpty}</p>}
  </>;
}

/** Handoff: stop the source, continue in another session (or under another agent in this one). */
export function HubHandoff({ agents, selected, target, agent, note, busy, labels, onTarget, onAgent, onNote, onSend }: {
  agents: HubAgent[]; selected: string; target: string; agent: string; note: string; busy: boolean; labels: AppCopy;
  onTarget: (value: string) => void; onAgent: (value: string) => void; onNote: (value: string) => void; onSend: () => void;
}) {
  const others = agents.filter(row => row.sessionId !== selected && row.role !== "main");
  return <>
    <form className="hub-inline-form" onSubmit={event => { event.preventDefault(); onSend(); }}>
      <fieldset className="hub-handoff">
        <legend>{labels.hubHandoff}</legend>
        <label>{labels.hubHandoffTarget}<select value={target} onChange={event => onTarget(event.target.value)}>
          <option value="">{labels.hubHandoffSame}</option>
          {others.map(row => <option key={row.sessionId} value={row.sessionId}>{row.agent || row.role || row.sessionId}</option>)}
        </select></label>
        <label>{labels.hubHandoffAgent}<input value={agent} maxLength={128} onChange={event => onAgent(event.target.value)} /></label>
        <label>{labels.hubHandoffNote}<textarea value={note} maxLength={4096} onChange={event => onNote(event.target.value)} /></label>
        <Button size="sm" type="submit" disabled={busy}>{labels.hubHandoffSend}</Button>
      </fieldset>
    </form>
    <p className="hub-hint">{labels.hubHandoffHint}</p>
  </>;
}

/** The root's live Task Lease claims. An expired row is one Core already recovered from. */
export function HubLeases({ leases, labels }: { leases: HubTaskLease[]; labels: AppCopy }) {
  return <div className="hub-leases" role="region" aria-label={labels.hubLeases}>
    <h4>{labels.hubLeases}</h4>
    {!leases.length && <p className="tp-pane-muted">{labels.hubLeaseEmpty}</p>}
    {!!leases.length && <table>
      <thead><tr><th>{labels.hubLeaseUnit}</th><th>{labels.hubLeaseHolder}</th><th>{labels.hubLeaseExpires}</th></tr></thead>
      <tbody>{leases.map(lease => <tr key={`${lease.rootId}:${lease.unitId}`}>
        <th scope="row">{lease.unitId}</th>
        <td>{lease.holder}</td>
        <td>{new Date(lease.expiresAt).toLocaleTimeString()}{lease.expired ? ` · ${labels.hubLeaseExpired}` : ""}</td>
      </tr>)}</tbody>
    </table>}
  </div>;
}

/** The root's streamed output, bounded: a pane buffer, never a second transcript. */
export function HubOutput({ events, labels }: { events: RuntimeEvent[]; labels: AppCopy }) {
  return <div className="hub-output" role="region" aria-label={labels.hubOutput}>
    <h4>{labels.hubOutput}</h4>
    {!events.length ? <p className="tp-pane-muted">{labels.hubOutputEmpty}</p>
      : <pre>{events.map(event => `[${event.type}] ${String(event.data?.chunk ?? event.data?.text ?? "")}`).join("\n")}</pre>}
  </div>;
}