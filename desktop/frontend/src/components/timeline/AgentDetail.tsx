import { useRef, useState, type ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { HubAgent, WorkerMessage } from "../../lib/hub-types";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { AgentPauseBar, PauseNextToggle, PausePoints, useRunDebug } from "./AgentDebug";
import { boundaryWord } from "./agent-debug-copy";
import { agentName, HubStateMark } from "./TimelineAgents";
import { fill } from "../../lib/i18n/fill";
import { clockTime, coreTime, hubState } from "./timeline-copy";
import type { AgentHub } from "./useAgentHub";

function deliveryWord(message: WorkerMessage, labels: AppCopy): string {
  switch (message.delivery) {
    case "acked": return labels.hubDeliveryAcked;
    case "delivered": return labels.hubDeliveryDelivered;
    default: return labels.hubDeliveryQueued;
  }
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return <div><dt>{label}</dt><dd>{children}</dd></div>;
}

type Props = {
  agent: HubAgent;
  hub: AgentHub;
  root: string;
  labels: AppCopy;
  /** Extra content after the agent's own (the narrow layouts put the task list here). */
  children?: ReactNode;
  onOpenSession: (sessionId: string) => void;
};

/**
 * One agent of the Hub (module-2-agents DESIGN §14.7): its state, its controls as Hub commands, steers,
 * messages with it, handoff and its live output. Every action goes through `hub`, which sends it with
 * the revision the view was read at and reads the view again when Core says it moved on.
 */
export function AgentDetail({ agent, hub, root, labels, children, onOpenSession }: Props) {
  const [steer, setSteer] = useState("");
  const [body, setBody] = useState("");
  const messageId = useRef(crypto.randomUUID());
  const [target, setTarget] = useState("");
  const [handoffAgent, setHandoffAgent] = useState("");
  const [note, setNote] = useState("");
  const id = agent.sessionId;
  const state = hubState(agent.state, labels);
  const startedAt = coreTime(agent.startedAt);
  const run = useRunDebug(agent);
  // A live run held at a boundary: its controls move into the pause bar. Core's interrupted(paused)
  // is a pause whose run ended with the app, so there is nothing left to continue (DESIGN §2.6).
  const held = agent.live && (agent.state === "paused" || agent.state === "pause_requested");
  const interruptedPause = agent.state === "interrupted(paused)";
  const steers = hub.steers.filter((row) => row.sessionId === id);
  const messages = hub.messages.filter((message) => message.senderId === id || message.recipientId === id);
  const others = (hub.view?.agents ?? []).filter((row) => row.sessionId !== id && row.role !== "main");
  const output = hub.output.filter((event) => event.sessionId === id || (!event.sessionId && id === root));

  const sendSteer = async () => {
    const text = steer.trim();
    if (text && await hub.steer(id, text)) setSteer("");
  };
  const sendMessage = async () => {
    if (!body.trim()) return;
    if (await hub.sendMessage(id, messageId.current, body)) {
      setBody("");
      messageId.current = crypto.randomUUID();
    }
  };
  const handoff = async () => {
    if (await hub.handoff(id, { target: target || undefined, agent: handoffAgent.trim() || undefined, note: note.trim() || undefined })) {
      setNote("");
    }
  };

  return (
    <div className="tl-detail-body">
      <header className="tl-detail-head">
        <HubStateMark state={agent.state} labels={labels} />
        <h3>{agentName(agent, id)}</h3>
        <span className={`tl-state-word status-glyph ${state.tone}`}>{state.word}</span>
        {id !== root && (
          <Button size="sm" variant="ghost" icon={<Icon name="open" size={13} />} onClick={() => onOpenSession(id)}>{labels.tlOpenSession}</Button>
        )}
      </header>
      <dl className="tl-facts">
        <Fact label={labels.hubModelLabel}>{agent.model || labels.runtimeUnknown}</Fact>
        <Fact label={labels.hubBoundaryLabel}>{[agent.boundary?.event ? boundaryWord(agent.boundary.event, labels) : "", agent.boundary?.step ? fill(labels.tlStep, { n: agent.boundary.step }) : ""].filter(Boolean).join(" · ") || "—"}</Fact>
        <Fact label={labels.hubToolLabel}>{agent.currentTool?.name || "—"}</Fact>
        <Fact label={labels.hubUsageLabel}>{agent.spend ? labels.tlUsage(agent.spend.totalTokens.toLocaleString(), agent.spend.requests) : labels.runtimeUnknown}</Fact>
        <Fact label={labels.hubStartedLabel}>{startedAt ? clockTime(startedAt) : "—"}</Fact>
        {/* What the agent holds open; the debug and kernel panels themselves live in their modules (PLAN §3). */}
        {Boolean(agent.jobs?.length) && <Fact label={labels.hubJobs}>{agent.jobs!.length}</Fact>}
        {Boolean(agent.debug?.length) && <Fact label={labels.hubDebugSessions}>{agent.debug!.length}</Fact>}
        {Boolean(agent.eval?.length) && <Fact label={labels.hubKernels}>{agent.eval!.length}</Fact>}
      </dl>
      {held && <AgentPauseBar agent={agent} hub={hub} run={run} labels={labels} />}
      {hub.notice && <p className="tl-notice" role="status">{hub.notice}</p>}
      {interruptedPause && <p className="tl-hint">{labels.dbgInterruptedPaused}</p>}
      <div className="tl-actions">
        {!held && (
          <Button size="sm" disabled={hub.busy || !agent.live} title={agent.live ? undefined : labels.hubCommandInactive} icon={<Icon name="paused" size={13} />} onClick={() => void hub.command(id, "pause")}>{labels.hubPause}</Button>
        )}
        <Button size="sm" disabled={hub.busy || !agent.live} title={agent.live ? undefined : labels.hubCommandInactive} icon={<Icon name="stop" size={13} />} onClick={() => void hub.command(id, "cancel")}>{labels.hubCancel}</Button>
        {!agent.parentSessionId && (agent.role === "main" || id === root) && (
          // HB-D14 / SR-08: Hub retry cannot replay original Host Start limits; direct top-level agents
          // to continue explicitly in conversation under current settings. Child agents offer no direct
          // Hub retry because Core enforces parent launch authority (HB-D08 / SR-09).
          <Button size="sm" disabled={agent.live} title={agent.live ? labels.tlStillRunning : labels.hubRetryInThreadHint} icon={<Icon name="retry" size={13} />} onClick={() => onOpenSession(id)}>{labels.hubRetryInThread}</Button>
        )}
      </div>
      {(Boolean(agent.parentSessionId) || (agent.role !== "main" && id !== root)) && (
        <p className="tl-hint">{labels.childRestartHint}</p>
      )}
      <PauseNextToggle sessionId={id} labels={labels} />
      <PausePoints agent={agent} run={run} labels={labels} onSent={hub.refresh} />

      <section className="tl-section">
        <div className="section-label">{labels.hubSteer}</div>
        <form className="tl-inline-form" onSubmit={(event) => { event.preventDefault(); void sendSteer(); }}>
          <textarea
            aria-label={labels.hubSteer}
            value={steer}
            maxLength={4096}
            rows={2}
            placeholder={labels.hubSteerPlaceholder}
            onChange={(event) => setSteer(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter" && event.metaKey && !event.nativeEvent.isComposing) {
                event.preventDefault();
                void sendSteer();
              }
            }}
          />
          <Button size="sm" type="submit" disabled={hub.busy || !steer.trim()}>{labels.hubSteerSend}</Button>
        </form>
        <p className="tl-hint">{labels.hubSteerHint}</p>
        {steers.length > 0 && (
          <ol className="tl-steers">
            {steers.map((row) => (
              <li key={row.commandId}>
                <span className={`tl-pill${row.status === "applied" ? " is-ok" : ""}`}>{row.status === "applied" ? labels.hubSteerApplied : row.status === "unknown" ? labels.hubSteerUnknown : labels.hubSteerQueued}</span>
                <span>{row.text}</span>
              </li>
            ))}
          </ol>
        )}
      </section>

      <section className="tl-section">
        <div className="section-label">{labels.hubMessages}<span className="section-count">{messages.length}</span></div>
        {messages.length === 0 ? <p className="tl-hint">{labels.hubMessageEmpty}</p> : (
          <ol className="tl-messages">
            {messages.map((message) => (
              <li key={message.seq}>
                <div className="tl-message-head">
                  <span>{message.senderId === id ? `→ ${message.recipientId}` : `← ${message.senderId}`}</span>
                  <time dateTime={message.createdAt}>{clockTime(message.createdAt)}</time>
                  <span className={`tl-pill${message.delivery === "acked" ? " is-ok" : ""}`}>{deliveryWord(message, labels)}</span>
                </div>
                <p>{message.withdrawn ? labels.tlMessageWithdrawn : message.body}</p>
              </li>
            ))}
          </ol>
        )}
        {id !== root && (
          <form className="tl-inline-form" onSubmit={(event) => { event.preventDefault(); void sendMessage(); }}>
            <textarea aria-label={labels.hubBody} value={body} maxLength={8192} rows={2} placeholder={labels.hubBody} onChange={(event) => setBody(event.target.value)} />
            <Button size="sm" type="submit" disabled={hub.busy || !body.trim()}>{labels.hubSend}</Button>
          </form>
        )}
        <p className="tl-hint">{labels.hubMessageHint}</p>
      </section>

      <details className="tl-section">
        <summary className="section-label"><Icon name="expand" size={12} className="tl-disclosure" />{labels.hubHandoff}</summary>
        <form className="tl-handoff" onSubmit={(event) => { event.preventDefault(); void handoff(); }}>
          <label>{labels.hubHandoffTarget}
            <select value={target} onChange={(event) => setTarget(event.target.value)}>
              <option value="">{labels.hubHandoffSame}</option>
              {others.map((row) => <option key={row.sessionId} value={row.sessionId}>{agentName(row, row.sessionId)}</option>)}
            </select>
          </label>
          <label>{labels.hubHandoffAgent}<input value={handoffAgent} maxLength={128} onChange={(event) => setHandoffAgent(event.target.value)} /></label>
          <label>{labels.hubHandoffNote}<textarea value={note} maxLength={4096} rows={2} onChange={(event) => setNote(event.target.value)} /></label>
          <Button size="sm" type="submit" disabled={hub.busy}>{labels.hubHandoffSend}</Button>
        </form>
        <p className="tl-hint">{labels.hubHandoffHint}</p>
      </details>

      <details className="tl-section">
        <summary className="section-label"><Icon name="expand" size={12} className="tl-disclosure" />{labels.hubOutput}<span className="section-count">{output.length}</span></summary>
        {output.length === 0 ? <p className="tl-hint">{labels.hubOutputEmpty}</p>
          : <pre className="tl-pre">{output.map((event) => String(event.data?.chunk ?? event.data?.text ?? "")).join("")}</pre>}
      </details>
      {children}
    </div>
  );
}
