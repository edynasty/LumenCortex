/*
 * The words of the Timeline view (module-2-agents DESIGN §14.5, §14.8): a row's title, secondary text
 * and result word, a run group's header, the Hub's agent and task states. A type this build does not
 * describe is written as Core's type name. The result word always says what the colour repeats.
 */
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { IconName } from "../primitives/icons";
import type { TimelineGroup, TimelineOutcome, TimelineRow } from "./timeline-model";

export type Tone = "bad" | "warn" | "ok";
export type RowText = { title: string; detail: string; end: string; icon: IconName; tone?: Tone };

function text(value: unknown): string {
  return typeof value === "string" ? value : typeof value === "number" ? String(value) : "";
}

export function fill(template: string, values: Record<string, string | number>): string {
  return template.replace(/\{(\w+)\}/g, (match, key: string) => (key in values ? String(values[key]) : match));
}

export function formatDuration(ms: number, labels: AppCopy): string {
  if (ms < 1000) return fill(labels.tlMillis, { n: Math.round(ms) });
  const seconds = ms / 1000;
  // One decimal under ten seconds (2.5 s), none when it is zero (2 s).
  if (seconds < 60) return fill(labels.tlSeconds, { n: seconds < 10 ? Number(seconds.toFixed(1)) : Math.round(seconds) });
  const whole = Math.round(seconds);
  return fill(labels.tlMinutes, { m: Math.floor(whole / 60), s: whole % 60 });
}

/** The agent debugger's control state, in the Hub's words where it has them. */
function debugStateWord(status: string, labels: AppCopy): string {
  switch (status) {
    case "running": return labels.tlHubRunning;
    case "pause_requested": return labels.tlHubPausing;
    case "paused": return labels.tlHubPaused;
    case "closed": return labels.tlDebugClosed;
    default: return status;
  }
}

/**
 * Core's time, or undefined when it has none. Go writes a zero `time.Time` as "0001-01-01T00:00:00Z"
 * even under `omitempty` (the Hub's `startedAt` for an agent that is not running).
 */
export function coreTime(iso: string | undefined): string | undefined {
  return iso && !iso.startsWith("0001-01-01T") ? iso : undefined;
}

/** `HH:MM:SS` in the window's time zone; Core's time string when it does not parse. */
export function clockTime(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  return [date.getHours(), date.getMinutes(), date.getSeconds()].map((part) => String(part).padStart(2, "0")).join(":");
}

export function outcomeWord(outcome: TimelineOutcome, labels: AppCopy): string {
  switch (outcome) {
    case "ok": return labels.tlOk;
    case "failed": return labels.tlFailed;
    case "denied": return labels.tlDenied;
    case "running": return labels.tlRunning;
    case "switched": return labels.tlSwitched;
  }
}

function outcomeTone(outcome: TimelineOutcome | undefined): Tone | undefined {
  if (outcome === "failed" || outcome === "denied") return "bad";
  if (outcome === "switched") return "warn";
  return undefined;
}

function step(data: Record<string, unknown> | undefined, labels: AppCopy): string {
  const value = text(data?.step);
  return value ? fill(labels.tlStep, { n: value }) : "";
}

function joined(...parts: string[]): string {
  return parts.filter(Boolean).join(" · ");
}

export function describeRow(row: TimelineRow, labels: AppCopy): RowText {
  const { event } = row;
  const data = event.data;
  const end = row.outcome ? outcomeWord(row.outcome, labels) : "";
  const tone = outcomeTone(row.outcome);
  switch (event.type) {
    case "run.started":
      return { title: labels.tlRunStarted, detail: "", end: "", icon: "run" };
    case "run.stopped":
      return { title: labels.tlRunStopped, detail: "", end: "", icon: "done" };
    case "llm.request":
      return { title: joined(labels.tlModelRequest, step(data, labels)), detail: text(data?.model), end: text(data?.messages) ? fill(labels.tlMessages, { n: text(data?.messages) }) : "", icon: "model" };
    case "llm.complete":
      return { title: joined(labels.tlModelReply, step(data, labels)), detail: text(data?.model), end: row.durationMs !== undefined ? formatDuration(row.durationMs, labels) : "", icon: "model" };
    case "provider.failover":
      return { title: labels.tlFailover, detail: joined(text(data?.modelRef), text(data?.nextModelRef) ? `→ ${text(data?.nextModelRef)}` : "", text(data?.failure)), end, icon: "retry", tone };
    case "provider.recovered":
      return { title: labels.tlRecovered, detail: text(data?.modelRef), end: "", icon: "model" };
    case "provider.retry":
      return { title: labels.tlProviderRetry, detail: joined(text(data?.modelRef), text(data?.failure)), end: "", icon: "retry" };
    case "tool.start":
    case "tool.end": {
      const name = text(data?.name) || text(row.start?.data?.name) || labels.tlTool;
      const duration = row.durationMs !== undefined ? formatDuration(row.durationMs, labels) : "";
      return { title: name, detail: step(data, labels), end: joined(duration, end), icon: "tool", tone };
    }
    case "subagent.spawned":
    case "subagent.spawn":
      return { title: labels.tlSubagentStarted, detail: joined(text(data?.agent), text(data?.childSessionId) || text(data?.sessionId)), end: "", icon: "subagent" };
    case "subagent.stopped":
      return { title: labels.tlSubagentStopped, detail: joined(text(data?.agent), text(data?.status)), end: "", icon: "subagent" };
    case "subagent.start_failed":
      return { title: labels.tlSubagentFailed, detail: text(data?.agent), end: labels.tlFailed, icon: "failed", tone: "bad" };
    case "agent.steer.queued":
      return { title: labels.tlSteerQueued, detail: "", end: "", icon: "send" };
    case "agent.steer.applied":
      return { title: labels.tlSteerApplied, detail: "", end: "", icon: "send" };
    case "agent.paused":
      return { title: labels.tlAgentPaused, detail: step(data, labels), end: "", icon: "paused" };
    case "agent.resumed":
      return { title: labels.tlAgentResumed, detail: "", end: "", icon: "run" };
    case "agent.handoff":
      return { title: labels.tlHandoff, detail: text(data?.agent), end: "", icon: "link" };
    case "agent.handoff.failed":
      return { title: labels.tlHandoff, detail: text(data?.agent), end: labels.tlFailed, icon: "failed", tone: "bad" };
    case "hub.command.accepted":
    case "hub.command.rejected": {
      const rejected = event.type === "hub.command.rejected";
      return { title: labels.tlCommand, detail: "", end: rejected ? labels.tlRejected : "", icon: "command", tone: rejected ? "warn" : undefined };
    }
    case "workflow.gate_waiting":
      return { title: labels.tlGateWaiting, detail: "", end: "", icon: "gate", tone: "warn" };
    case "workflow.approved":
      return { title: labels.tlGateApproved, detail: "", end: "", icon: "gate" };
    case "workflow.transition":
      return { title: labels.tlWorkflowTransition, detail: step(data, labels), end: "", icon: "workflow" };
    case "session.complete":
      return { title: labels.tlTurnFinished, detail: step(data, labels), end: "", icon: "done" };
    case "session.failed":
      return { title: labels.tlRunFailed, detail: step(data, labels), end: labels.tlFailed, icon: "failed", tone: "bad" };
    case "session.interrupted":
      return { title: labels.tlTurnInterrupted, detail: text(data?.kind), end: labels.tlInterrupted, icon: "interrupted", tone: "warn" };
    case "session.start":
      return { title: labels.tlTurnStarted, detail: "", end: "", icon: "run" };
    case "worktree.created":
      return { title: labels.tlWorktreeCreated, detail: "", end: "", icon: "worktree" };
    case "worktree.applied":
      return { title: labels.tlWorktreeApplied, detail: text(data?.commits) ? fill(labels.tlCommits, { n: text(data?.commits) }) : "", end: "", icon: "worktree" };
    case "worktree.removed":
      return { title: labels.tlWorktreeRemoved, detail: "", end: "", icon: "worktree" };
    case "checkpoint.saved":
      return { title: labels.tlCheckpointSaved, detail: "", end: "", icon: "history" };
    case "checkpoint.error":
      return { title: labels.tlCheckpointFailed, detail: "", end: labels.tlFailed, icon: "failed", tone: "bad" };
    case "budget.spend": {
      // Core's running total for the run. Tokens the provider reported and Core's estimate for requests
      // it did not report are kept apart; an estimate is marked as one and never added to known usage.
      const known = Number(data?.knownTokens) || 0;
      const estimated = Number(data?.estimatedTokens) || 0;
      const approx = `≈${estimated.toLocaleString()}`;
      const tokens = estimated > 0 ? (known > 0 ? `${known.toLocaleString()} + ${approx}` : approx) : known.toLocaleString();
      return { title: labels.tlSpend, detail: labels.tlUsage(tokens, Number(data?.modelRequests) || 0), end: "", icon: "effort" };
    }
    case "debug.agent.state":
      return { title: labels.tlDebugControl, detail: joined(text(data?.phase), text(data?.name), step(data, labels)), end: debugStateWord(text(data?.status), labels), icon: "debug" };
  }
  return {
    title: event.type,
    detail: text(data?.name) || text(data?.state) || text(data?.status),
    end: row.problem ? labels.tlError : "",
    icon: row.problem ? "failed" : row.category === "agents" ? "subagent" : row.category === "tools" ? "tool" : "note",
    tone: row.problem ? "bad" : undefined,
  };
}

export function groupHeader(group: TimelineGroup, labels: AppCopy): { title: string; state: string; tone?: Tone } {
  const title = group.runId ? joined(labels.tlRun, clockTime(group.startedAt)) : labels.tlOutsideRun;
  if (!group.runId) return { title, state: "" };
  if (!group.stopped) return { title, state: labels.tlInProgress };
  const span = group.endedAt ? Date.parse(group.endedAt) - Date.parse(group.startedAt) : NaN;
  const duration = Number.isFinite(span) && span >= 0 ? formatDuration(span, labels) : "";
  if (group.ending === "failed") return { title, state: joined(labels.tlRunEndedError, duration), tone: "bad" };
  if (group.ending === "interrupted") return { title, state: joined(labels.tlInterrupted, duration), tone: "warn" };
  return { title, state: joined(labels.tlRunEnded, duration) };
}

/** A Hub agent state's word and glyph (DESIGN §14.8); `running` draws the activity ring instead. */
export function hubState(state: string, labels: AppCopy): { word: string; icon: IconName | "ring"; tone: string } {
  switch (state) {
    case "running": return { word: labels.tlHubRunning, icon: "ring", tone: "is-running" };
    case "pause_requested": return { word: labels.tlHubPausing, icon: "paused", tone: "is-idle" };
    // "interrupted(paused)": the run was paused when its process ended (Core HubStateInterruptedStop).
    case "paused":
    case "interrupted(paused)": return { word: labels.tlHubPaused, icon: "paused", tone: "is-idle" };
    case "cancelling": return { word: labels.tlHubCancelling, icon: "stop", tone: "is-idle" };
    case "waiting_gate": return { word: labels.tlHubGate, icon: "gate", tone: "is-gate" };
    case "completed": return { word: labels.tlHubCompleted, icon: "done", tone: "is-ended" };
    case "failed": return { word: labels.tlHubFailed, icon: "failed", tone: "is-failed" };
    case "interrupted": return { word: labels.tlHubInterrupted, icon: "interrupted", tone: "is-interrupted" };
    case "idle":
    case "created": return { word: labels.tlHubIdle, icon: "idle", tone: "is-idle" };
    default: return { word: state || labels.runtimeUnknown, icon: "idle", tone: "is-idle" };
  }
}

/** A Hub task state's word (Core's task projection: dependencies, assignment, verification). */
export function taskState(state: string, labels: AppCopy): { word: string; icon: IconName; tone: string } {
  switch (state) {
    case "pending": return { word: labels.tlTaskPending, icon: "idle", tone: "is-idle" };
    case "ready": return { word: labels.tlTaskReady, icon: "idle", tone: "is-running" };
    case "assigned": return { word: labels.tlTaskAssigned, icon: "subagent", tone: "is-elsewhere" };
    case "running": return { word: labels.tlHubRunning, icon: "subagent", tone: "is-running" };
    case "blocked": return { word: labels.tlTaskBlocked, icon: "gate", tone: "is-gate" };
    case "completed": return { word: labels.tlTaskCompleted, icon: "done", tone: "is-ended" };
    case "failed": return { word: labels.tlHubFailed, icon: "failed", tone: "is-failed" };
    case "cancelled": return { word: labels.tlTaskCancelled, icon: "stop", tone: "is-ended" };
    default: return { word: state || labels.runtimeUnknown, icon: "idle", tone: "is-idle" };
  }
}
