import { useEffect, useState, type MouseEvent } from "react";
import { bridge } from "../../lib/bridge";
import {
  AGENT_DEBUG_EVENTS,
  breakpointsOf,
  MAX_PAUSE_POINTS,
  newPausePointId,
  sameBreakpoints,
  setPauseNext,
  setPausePoints,
  TOOL_EVENTS,
  usePausePlan,
  type AgentDebugEvent,
  type PausePoint,
} from "../../lib/agent-pause-points";
import type { HubAgent } from "../../lib/hub-types";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { AgentDebugSnapshot } from "../../types";
import { Button } from "../primitives/Button";
import { ContextMenu } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { boundaryWord, pausePointText, pauseReasonWord } from "./agent-debug-copy";
import { fill } from "../../lib/i18n/fill";
import type { AgentHub } from "./useAgentHub";

/** Pause between watch reads that returned no frame at once (the Host normally waits up to 20s). */
const WATCH_IDLE_MS = 1000;

export type RunDebug = { snapshot?: AgentDebugSnapshot; error: string; reload: () => void };

/**
 * Core's debug controller of the agent's live run (module-4-debug DESIGN §2.5): read once when the
 * detail opens and again whenever the Hub view's revision moves (every command and every stop moves
 * it), never polled. No live run, no read.
 */
export function useRunDebug(agent: HubAgent): RunDebug {
  const [snapshot, setSnapshot] = useState<AgentDebugSnapshot>();
  const [error, setError] = useState("");
  const [nonce, setNonce] = useState(0);
  const runId = agent.live ? agent.runId ?? "" : "";
  useEffect(() => {
    setError("");
    if (!runId) {
      setSnapshot(undefined);
      return;
    }
    let disposed = false;
    bridge.agentDebugSnapshot(agent.sessionId).then(
      (value) => { if (!disposed) setSnapshot(value.runId === runId ? value : undefined); },
      (cause) => { if (!disposed) setError(String(cause)); },
    );
    void (async () => {
      let after = "";
      try {
        while (!disposed) {
          const batch = await bridge.watchAgentDebug(agent.sessionId, runId, after);
          if (disposed || batch.unavailable) return;
          const latest = batch.items.at(-1)?.snapshot;
          if (latest?.runId === runId) {
            setSnapshot(latest);
            after = latest.revision.toString();
          }
          if (batch.items.some((item) => item.kind === "end")) return;
          // The Host waits for a frame; an empty batch that came back at once must not spin.
          if (batch.items.length === 0) await new Promise((resolve) => setTimeout(resolve, WATCH_IDLE_MS));
        }
      } catch (cause) {
        if (!disposed) setError(String(cause));
      }
    })();
    return () => { disposed = true; };
  }, [agent.sessionId, runId, agent.revision, nonce]);
  return { snapshot, error, reload: () => setNonce((value) => value + 1) };
}

// "Next boundary" is the step one reaches for; the three that run on to a kind of boundary sit in
// "Step to", each with what it stops at, so the bar stays one row at the detail's width.
const STEP_TO = [
  { unit: "model", label: "dbgStepModel", hint: "dbgStepModelHint" },
  { unit: "tool", label: "dbgStepTool", hint: "dbgStepToolHint" },
  { unit: "turn", label: "dbgStepTurn", hint: "dbgStepTurnHint" },
] as const;

/**
 * Where a paused run stopped and how to move it on (DESIGN §2.1). Continue and the steps are Hub
 * commands, so they carry the view's revision like pause and cancel do.
 */
export function AgentPauseBar({ agent, hub, run, labels }: { agent: HubAgent; hub: AgentHub; run: RunDebug; labels: AppCopy }) {
  const plan = usePausePlan(agent.sessionId);
  const [menuAt, setMenuAt] = useState<{ x: number; y: number; endX: number; endY: number }>();
  const pausing = agent.state === "pause_requested";
  const boundary = agent.boundary;
  const where = [
    fill(labels.dbgStoppedAt, { boundary: boundaryWord(boundary?.event ?? "", labels) }),
    boundary?.tool,
    boundary?.step ? fill(labels.tlStep, { n: boundary.step }) : "",
    boundary?.failed ? labels.dbgToolFailed : "",
    boundary?.denied ? labels.dbgDenied : "",
  ].filter(Boolean).join(" · ");
  const recorded = agent.paused && agent.paused.runId === agent.runId ? agent.paused.reason : undefined;
  const reason = pauseReasonWord(recorded ?? run.snapshot?.reason, plan.points, labels);
  const disabled = pausing || hub.busy;
  const step = (unit: string) => void hub.command(agent.sessionId, "step", { unit });
  // The menu opens under the split as a whole, from its left edge or ending at its right one; with no
  // room under it, above it. It never covers the split, so a second press cannot land on a step.
  const openMenu = (event: MouseEvent<HTMLButtonElement>) => {
    const rect = (event.currentTarget.parentElement ?? event.currentTarget).getBoundingClientRect();
    setMenuAt({ x: rect.left, y: rect.bottom + 4, endX: rect.right, endY: rect.top - 4 });
  };
  return (
    <section className={`dbg-bar${pausing ? " is-pausing" : ""}`} role="group" aria-label={labels.dbgBar}>
      <div className="dbg-bar-text">
        <Icon name="paused" size={14} />
        <div>
          <p className="dbg-bar-where">{pausing ? labels.dbgPausing : where}</p>
          {!pausing && reason && <p className="dbg-bar-why">{fill(labels.dbgReason, { reason })}</p>}
        </div>
      </div>
      <div className="dbg-bar-actions">
        <Button size="sm" variant="primary" disabled={disabled} icon={<Icon name="run" size={13} />} onClick={() => void hub.command(agent.sessionId, "resume")}>{labels.dbgContinue}</Button>
        {/* Next boundary and, joined to it, the menu of the steps that run on to one kind of boundary. */}
        <span className="dbg-split">
          <Button size="sm" disabled={disabled} title={labels.dbgStepAgentHint} icon={<Icon name="step" size={13} />} onClick={() => step("agent")}>{labels.dbgStepAgent}</Button>
          <Button size="sm" disabled={disabled} aria-label={labels.dbgStepTo} title={labels.dbgStepTo} aria-haspopup="menu" aria-expanded={Boolean(menuAt)} icon={<Icon name="collapse" size={12} />} onClick={openMenu} />
        </span>
      </div>
      <ContextMenu
        open={Boolean(menuAt)}
        at={menuAt ?? { x: 0, y: 0 }}
        label={labels.dbgStepTo}
        items={STEP_TO.map((item) => ({ id: item.unit, label: labels[item.label], detail: labels[item.hint], icon: "step", run: () => step(item.unit) }))}
        onClose={() => setMenuAt(undefined)}
        className="option-menu"
      />
    </section>
  );
}

/** "Pause when the next turn starts" (DESIGN §2.2): one turn's intent, turned off once a run took it. */
export function PauseNextToggle({ sessionId, labels }: { sessionId: string; labels: AppCopy }) {
  const plan = usePausePlan(sessionId);
  return (
    <div className="dbg-next">
      <label className="dbg-check">
        <input type="checkbox" checked={plan.pauseNext} onChange={(event) => setPauseNext(sessionId, event.target.checked)} />
        {labels.dbgPauseNext}
      </label>
      <p className="tl-hint">{labels.dbgPauseNextHint}</p>
    </div>
  );
}

function isStale(cause: unknown): boolean {
  return /stale/i.test(String(cause));
}

/**
 * The session's pause points (DESIGN §2.3): saved on this machine, carried by every run Desktop
 * starts, and sent to the live run as a whole table when edited. A run that did not start with them
 * (a sub-agent, a Hub retry) is said so, with an explicit apply; nothing is sent behind the person.
 */
export function PausePoints({ agent, run, labels, onSent }: { agent: HubAgent; run: RunDebug; labels: AppCopy; onSent: () => void }) {
  const plan = usePausePlan(agent.sessionId);
  const [event, setEvent] = useState<AgentDebugEvent>("BeforeToolCall");
  const [tool, setTool] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const live = run.snapshot;
  const differs = Boolean(live && !live.breakpointsUnknown && !sameBreakpoints(plan.points, live.breakpoints ?? []));
  // Saved points that would stop the run, or else the run's points that stop it and were not set here.
  const savedActive = plan.points.some((point) => point.enabled);
  const foreign = (live?.breakpoints ?? []).filter((row) => row.enabled).length;
  const full = plan.points.length >= MAX_PAUSE_POINTS;

  const send = async (points: PausePoint[]) => {
    if (!live) return;
    setBusy(true);
    try {
      await bridge.controlAgentDebug({ sessionId: agent.sessionId, runId: live.runId, revision: live.revision, action: "breakpoints", breakpoints: breakpointsOf(points) });
      setError("");
    } catch (cause) {
      setError(isStale(cause) ? labels.hubCommandStale : String(cause));
    } finally {
      setBusy(false);
      run.reload();
      onSent();
    }
  };
  const change = (points: PausePoint[]) => {
    setPausePoints(agent.sessionId, points);
    void send(points);
  };
  const add = () => {
    const name = TOOL_EVENTS.has(event) ? tool.trim() : "";
    change([...plan.points, { id: newPausePointId(), event, ...(name ? { tool: name } : {}), enabled: true }]);
    setTool("");
  };

  return (
    <details className="tl-section dbg-points" open={plan.points.length > 0 || differs || Boolean(run.error) || undefined}>
      <summary className="section-label"><Icon name="expand" size={12} className="tl-disclosure" />{labels.dbgPoints}<span className="section-count">{plan.points.length}</span></summary>
      {run.error && <p className="tl-error">{fill(labels.dbgPointsReadFailed, { error: run.error })} <button type="button" className="tl-link" onClick={run.reload}>{labels.retry}</button></p>}
      {live?.breakpointsUnknown && <p className="dbg-points-differ">server breakpoints not reported</p>}
      {differs && (
        <p className="dbg-points-differ">
          {savedActive ? labels.dbgPointsNotApplied : labels.dbgPointsForeign(foreign)}{" "}
          <button type="button" className="tl-link" disabled={busy} onClick={() => void send(plan.points)}>{savedActive ? labels.dbgPointsApply : labels.dbgPointsClear}</button>
        </p>
      )}
      {plan.points.length === 0 ? <p className="tl-hint">{labels.dbgPointsEmpty}</p> : (
        <ul className="dbg-point-list">
          {plan.points.map((point) => {
            const text = pausePointText(point, labels);
            return (
              <li key={point.id} className={point.enabled ? undefined : "is-off"}>
                <label className="dbg-check">
                  <input type="checkbox" checked={point.enabled} disabled={busy} onChange={(e) => change(plan.points.map((row) => row.id === point.id ? { ...row, enabled: e.target.checked } : row))} />
                  <span>{text}</span>
                </label>
                <IconButton size="sm" icon={<Icon name="close" size={12} />} label={fill(labels.dbgPointRemove, { point: text })} disabled={busy} onClick={() => change(plan.points.filter((row) => row.id !== point.id))} />
              </li>
            );
          })}
        </ul>
      )}
      <form className="dbg-point-add" onSubmit={(e) => { e.preventDefault(); if (!full && !busy) add(); }}>
        <label>{labels.dbgPointEvent}
          <select value={event} onChange={(e) => setEvent(e.target.value as AgentDebugEvent)}>
            {AGENT_DEBUG_EVENTS.map((name) => <option key={name} value={name}>{boundaryWord(name, labels)}</option>)}
          </select>
        </label>
        {TOOL_EVENTS.has(event) && (
          <label>{labels.dbgPointTool}<input value={tool} maxLength={128} spellCheck={false} onChange={(e) => setTool(e.target.value)} /></label>
        )}
        <Button size="sm" type="submit" disabled={full || busy} title={full ? fill(labels.dbgPointsFull, { n: MAX_PAUSE_POINTS }) : undefined}>{labels.dbgPointAdd}</Button>
      </form>
      {error && <p className="tl-error" role="alert">{error}</p>}
      <p className="tl-hint">{labels.dbgPointsHint}</p>
    </details>
  );
}
