/*
 * The conversation's debug sessions and the selected one's status and controls (module-4-debug DESIGN
 * §3.5, §3.7, §3.8). Commands are offered only to the controller Core names; a session the Agent
 * controls offers Take over, one the person controls offers Hand back. Stop asks whether the program
 * ends too, and the result says what Core actually did.
 */
import { useState } from "react";
import type { AppCopy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugSession, ProgramDebugStopInfo } from "../../../lib/program-debug-types";
import { Button } from "../../primitives/Button";
import { Dialog } from "../../primitives/Dialog";
import { Icon } from "../../primitives/Icon";
import { IconButton } from "../../primitives/IconButton";
import { fill } from "../../timeline/timeline-copy";
import { deadlineText, ownerWord, reasonWord, stateWord } from "./debug-copy";
import { isBroken, isGone } from "./debug-model";
import type { DebugCommand, ProgramDebug } from "./useProgramDebug";

type Props = { debug: ProgramDebug; labels: AppCopy };

/** The status dot's tone: paused amber, running green, starting blue, broken red, ended grey. */
export function stateTone(state: string): "stopped" | "running" | "starting" | "broken" | "ended" {
  if (state === "stopped") return "stopped";
  if (state === "running") return "running";
  if (state === "lost" || state === "cleanup_failed") return "broken";
  if (state === "starting" || state === "prepared" || state === "configuring") return "starting";
  return "ended";
}

function statusLine(session: ProgramDebugSession, stop: ProgramDebugStopInfo | undefined, exitCode: number | undefined, labels: AppCopy): string {
  const parts = [stateWord(session.state, labels)];
  const reason = stop?.reason ?? session.stopReason;
  if (session.state === "stopped" && reason) parts.push(reasonWord(reason, labels));
  if (session.state === "terminated" && exitCode !== undefined) parts.push(fill(labels.rdExitCode, { code: exitCode }));
  return parts.join(" · ");
}

export function DebugSessionBar({ debug, labels }: Props) {
  const [asking, setAsking] = useState(false);
  const { selected: session, sessions, busy, stop, programs } = debug;
  if (!session) return null;

  const mine = session.owner === "human";
  const live = !isGone(session);
  const paused = session.state === "stopped";
  const can = mine && live && !busy;
  const run = (action: DebugCommand) => void debug.command(action);
  const deadline = live ? deadlineText(session, labels) : "";
  const exception = paused && stop?.exception ? stop.exception.description || stop.exception.message || stop.exception.id : "";

  return (
    <div className="rd-session">
      {sessions.length > 1 ? (
        <div className="rd-sessions" role="listbox" aria-label={labels.rdSessions}>
          {sessions.map((item) => (
            <button
              key={item.id}
              type="button"
              role="option"
              aria-selected={item.id === session.id}
              className={`rd-session-row${item.id === session.id ? " is-active" : ""}`}
              onClick={() => debug.select(item.id)}
            >
              <span className={`rd-dot is-${stateTone(item.state)}`} aria-hidden />
              <span className="rd-session-name">{programs[item.id] || item.adapterId}</span>
              <span className="rd-session-state">{stateWord(item.state, labels)}</span>
            </button>
          ))}
        </div>
      ) : null}
      <div className={`rd-status is-${stateTone(session.state)}`} role="status" aria-live="polite">
        <span className={`rd-dot is-${stateTone(session.state)}`} aria-hidden />
        <span className="rd-status-text">{statusLine(session, stop, debug.exitCode, labels)}</span>
        <span className="rd-owner">{ownerWord(session.owner, labels)}</span>
      </div>
      {deadline || programs[session.id] ? (
        <p className="rd-meta">{[programs[session.id], session.adapterId, deadline].filter(Boolean).join(" · ")}</p>
      ) : null}
      {exception ? <p className="rd-callout is-warning"><Icon name="failed" size={13} />{exception}</p> : null}
      {isBroken(session) ? (
        <p className="rd-callout is-error" role="alert">
          <Icon name="disconnected" size={13} />
          <span><strong>{labels.rdLost}</strong>{session.error ? ` · ${session.error}` : ""}</span>
        </p>
      ) : null}
      {live && !isBroken(session) ? (
        <div className="rd-controls" role="toolbar" aria-label={labels.rdControls}>
          {paused ? (
            <IconButton size="sm" label={`${labels.rdContinue} (F5)`} icon={<Icon name="run" size={14} />} disabled={!can} onClick={() => run("continue")} />
          ) : (
            <IconButton size="sm" label={labels.rdPause} icon={<Icon name="paused" size={14} />} disabled={!can || session.state !== "running"} onClick={() => run("pause")} />
          )}
          <IconButton size="sm" label={`${labels.rdStepOver} (F10)`} icon={<Icon name="stepOver" size={14} />} disabled={!can || !paused} onClick={() => run("step_over")} />
          <IconButton size="sm" label={`${labels.rdStepInto} (F11)`} icon={<Icon name="stepInto" size={14} />} disabled={!can || !paused} onClick={() => run("step_into")} />
          <IconButton size="sm" label={`${labels.rdStepOut} (⇧F11)`} icon={<Icon name="stepOut" size={14} />} disabled={!can || !paused} onClick={() => run("step_out")} />
          <IconButton size="sm" className="rd-stop" label={`${labels.rdStop} (⇧F5)`} icon={<Icon name="stop" size={13} />} disabled={!can} onClick={() => setAsking(true)} />
          <span className="rd-controls-gap" />
          {mine ? (
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => void debug.transfer("agent")}>{labels.rdHandBack}</Button>
          ) : (
            <Button size="sm" disabled={busy} onClick={() => void debug.transfer("human")}>{labels.rdTakeover}</Button>
          )}
        </div>
      ) : null}
      {!mine && live ? <p className="rd-hint">{labels.rdAgentControls}</p> : null}
      <Dialog
        open={asking}
        title={labels.rdStopTitle}
        description={labels.rdStopBody}
        closeLabel={labels.cancel}
        onOpenChange={(open) => { if (!open) setAsking(false); }}
        footer={
          <>
            <Button onClick={() => setAsking(false)}>{labels.cancel}</Button>
            <Button onClick={() => { setAsking(false); void debug.stopSession(false); }}>{labels.rdStopDetach}</Button>
            <Button variant="danger" onClick={() => { setAsking(false); void debug.stopSession(true); }}>{labels.rdStopTerminate}</Button>
          </>
        }
      >
        {session.adapterId === "lldb" ? <p className="rd-dialog-note">{labels.rdStopDetachNote}</p> : null}
      </Dialog>
    </div>
  );
}
