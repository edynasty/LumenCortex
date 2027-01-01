/*
 * The Timeline view's reading of Core's runtime events (module-2-agents DESIGN §14.4–§14.5): which
 * events make a row, how a tool call's start and end become one row, how rows group by run, and the
 * category and problem flags the toolbar filters on. Pure: no labels, no bridge.
 */
import type { RuntimeEvent } from "../../types";

export type TimelineCategory = "run" | "model" | "tools" | "agents" | "other";
export type TimelineFilter = "all" | "model" | "tools" | "agents" | "problems";
export const TIMELINE_FILTERS: readonly TimelineFilter[] = ["all", "model", "tools", "agents", "problems"];

/** A row's result word: a finished tool, a refused one, one still running, or a model switched away from. */
export type TimelineOutcome = "ok" | "failed" | "denied" | "running" | "switched";

export type TimelineRow = {
  /** Stable across re-reads and across a tool call's end arriving: the first event's id. */
  key: string;
  /** The event the row stands for: the tool's end once it arrived, its start until then. */
  event: RuntimeEvent;
  /** A tool call's start, when the row pairs it with its end. */
  start?: RuntimeEvent;
  category: TimelineCategory;
  problem: boolean;
  outcome?: TimelineOutcome;
  /** Milliseconds: a paired tool call's span, or the elapsed time Core reports for a model reply. */
  durationMs?: number;
};

export type TimelineGroup = {
  /** The run id, or "" for events outside any run. */
  runId: string;
  rows: TimelineRow[];
  startedAt: string;
  /** The last row's time once the run stopped; undefined while it is in progress. */
  endedAt?: string;
  /**
   * How the run's turn ended, by the type of its terminal event (`session.failed`, `session.interrupted`).
   * Never from error text: Core does not store it (see timelineRows).
   */
  ending?: "failed" | "interrupted";
  stopped: boolean;
};

/** Live output never joins the timeline: it belongs to the agent's live output channel. */
export function isOutputEvent(type: string): boolean {
  return type.endsWith(".output") || type === "llm.delta" || type === "model.output";
}

/**
 * Whether an event is a timeline row: not live output, and not `subagent.event`, Core's live relay of each
 * of a sub-agent's events (its output chunks included) to the parent session. Core never stores the relay;
 * the sub-agent's own session has those events, and choosing the agent shows them.
 */
export function isTimelineEvent(type: string): boolean {
  return !isOutputEvent(type) && type !== "subagent.event" && type !== "watch.refresh" && type !== "watch.resync" && type !== "watch.closed";
}

export function eventKey(event: RuntimeEvent): string {
  return event.id ?? `${event.sessionId}:${event.seq}`;
}

function text(value: unknown): string {
  return typeof value === "string" ? value : "";
}

/** The tool call an event belongs to: the payload's id, else the correlation Core derived from it. */
function toolCallId(event: RuntimeEvent): string {
  return text(event.data?.toolCallId) || (event.type.startsWith("tool.") ? text(event.correlationId) : "");
}

export function categoryOf(type: string): TimelineCategory {
  if (type.startsWith("run.")) return "run";
  if (type.startsWith("llm.") || type.startsWith("provider.") || type.startsWith("context.") || type === "budget.spend") return "model";
  if (type.startsWith("tool.") || type.startsWith("shell.") || type.startsWith("edit.") || type.startsWith("check.") || type.startsWith("eval.")) return "tools";
  if (type.startsWith("agent.") || type.startsWith("debug.agent.") || type.startsWith("subagent.") || type.startsWith("worker.") || type.startsWith("task.") || type.startsWith("hub.")) return "agents";
  return "other";
}

/** A failure by its type: `*.failed`, `*.error`, a start that failed, a rejected command, an interrupted run. */
function failedType(type: string): boolean {
  return type.endsWith(".failed") || type.endsWith(".error") || type.endsWith(".start_failed") || type.endsWith(".rejected") || type === "session.interrupted";
}

function toolOutcome(end: RuntimeEvent): TimelineOutcome {
  if (end.data?.denied === true) return "denied";
  return end.data?.ok === false ? "failed" : "ok";
}

function span(start: RuntimeEvent, end: RuntimeEvent): number | undefined {
  const ms = Date.parse(end.at) - Date.parse(start.at);
  return Number.isFinite(ms) && ms >= 0 ? ms : undefined;
}

/**
 * An event time as milliseconds and the nanoseconds below them. Core writes RFC 3339 with the fraction's
 * trailing zeros removed (".1" and ".12"), so the strings do not sort as the instants do.
 */
function instant(at: string): [number, number] {
  const match = /^(.*T\d{2}:\d{2}:\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:?\d{2})$/.exec(at);
  if (!match) return [Date.parse(at), 0];
  const fraction = (match[2] ?? "").padEnd(9, "0");
  return [Date.parse(`${match[1]}.${fraction.slice(0, 3)}${match[3]}`), Number(fraction.slice(3, 9))];
}

/** Chronological order: Core's durable cursor where both have one, the event time otherwise. */
export function compareEvents(a: RuntimeEvent, b: RuntimeEvent): number {
  if (a.cursor && b.cursor) return a.cursor - b.cursor;
  const [aMs, aNs] = instant(a.at);
  const [bMs, bNs] = instant(b.at);
  const byTime = Number.isNaN(aMs) || Number.isNaN(bMs) ? (a.at < b.at ? -1 : a.at > b.at ? 1 : 0) : aMs - bMs || aNs - bNs;
  return byTime || (a.cursor ?? a.seq) - (b.cursor ?? b.seq);
}

/**
 * The rows of a window of events, in order. A tool call's start and end become one row placed where the
 * call started; a start with no end yet is a running row; an end whose start fell out of the window
 * stands alone without a duration.
 *
 * A row is read from what Core stores of its event: the metadata projection (internal/session
 * `journalPayloadStrings`: identifiers, names, statuses, numbers and flags). Content -- a tool's arguments
 * and result, error text, paths, branches, reasons -- is not stored; a live event may still carry it, but
 * rows never read it, so a row says the same while the run is live and after a reload. The selected row's
 * detail reads the arguments and result from the transcript (GetRuntimeEventDetails).
 */
export function timelineRows(events: RuntimeEvent[]): TimelineRow[] {
  const ordered = events.filter((event) => isTimelineEvent(event.type)).sort(compareEvents);
  const ends = new Map<string, RuntimeEvent>();
  for (const event of ordered) {
    const id = event.type === "tool.end" ? toolCallId(event) : "";
    if (id) ends.set(`${event.sessionId}:${id}`, event);
  }
  const paired = new Set<RuntimeEvent>();
  const rows: TimelineRow[] = [];
  for (const event of ordered) {
    if (paired.has(event)) continue;
    const category = categoryOf(event.type);
    if (event.type === "tool.start") {
      const id = toolCallId(event);
      const end = id ? ends.get(`${event.sessionId}:${id}`) : undefined;
      if (end) {
        paired.add(end);
        const outcome = toolOutcome(end);
        rows.push({ key: eventKey(event), event: end, start: event, category, outcome, problem: outcome !== "ok", durationMs: span(event, end) });
      } else {
        rows.push({ key: eventKey(event), event, category, outcome: "running", problem: false });
      }
      continue;
    }
    if (event.type === "tool.end") {
      const outcome = toolOutcome(event);
      rows.push({ key: eventKey(event), event, category, outcome, problem: outcome !== "ok" });
      continue;
    }
    if (event.type === "llm.complete") {
      const elapsed = Number(event.data?.elapsedMs);
      rows.push({ key: eventKey(event), event, category, problem: false, durationMs: Number.isFinite(elapsed) && elapsed >= 0 ? elapsed : undefined });
      continue;
    }
    if (event.type === "provider.failover") {
      rows.push({ key: eventKey(event), event, category, outcome: "switched", problem: true });
      continue;
    }
    rows.push({ key: eventKey(event), event, category, problem: failedType(event.type) });
  }
  return rows;
}

export function matchesFilter(row: TimelineRow, filter: TimelineFilter): boolean {
  if (filter === "all") return true;
  if (filter === "problems") return row.problem;
  return row.category === filter;
}

/**
 * The run a row belongs to. Core publishes a turn's `session.start` before it starts the run, so that
 * event has no run id; when the run's `run.started` is the very next row it opens that run's group.
 */
function runOf(rows: TimelineRow[], index: number): string {
  const event = rows[index].event;
  if (event.runId || event.type !== "session.start") return event.runId ?? "";
  const next = rows[index + 1]?.event;
  return next?.type === "run.started" && next.sessionId === event.sessionId ? next.runId ?? "" : "";
}

/**
 * Rows grouped by run, in order. A run's group ends at its `run.stopped`; rows without a run id (or a
 * run whose events arrive interleaved with another's) start a new group whenever the run changes.
 */
export function timelineGroups(rows: TimelineRow[]): TimelineGroup[] {
  const groups: TimelineGroup[] = [];
  rows.forEach((row, index) => {
    const runId = runOf(rows, index);
    let group = groups.at(-1);
    const opens = row.event.type === "run.started" || (row.event.type === "session.start" && runId !== "");
    if (!group || group.runId !== runId || (group.stopped && opens)) {
      group = { runId, rows: [], startedAt: (row.start ?? row.event).at, stopped: false };
      groups.push(group);
    }
    group.rows.push(row);
    if (row.event.type === "session.failed") group.ending = "failed";
    else if (row.event.type === "session.interrupted" && group.ending !== "failed") group.ending = "interrupted";
    if (row.event.type === "run.stopped") {
      group.stopped = true;
      group.endedAt = row.event.at;
    }
  });
  // Events outside a run have nothing to stop them: their group is not "in progress".
  for (const group of groups) if (!group.runId) group.stopped = true;
  return groups;
}
