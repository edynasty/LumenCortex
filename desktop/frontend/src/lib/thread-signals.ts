/*
 * The facts the thread's status signals show (COGNITIVE_WORKSPACE_DESIGN.md §4, DT-02a), read from what
 * Core already reports: the window's runtime events, the session's checks and the Hub view's spend.
 * Pure functions; nothing here asks Core for anything, and nothing is inferred that Core did not say.
 *
 * Deliberately absent: a context-window percentage and any money amount. Core has no Session token
 * window yet (CORE-REQ-16a) and records no price (HubSpend.costKnown is false), so neither is shown.
 */
import type { HubSpend, HubView } from "./hub-types";
import type { ChecksInfo, RuntimeEvent } from "../types";

/** The tool the run is in now, from the last `tool.start` of the session not yet ended. */
export type CurrentTool = { name: string; step?: number };

export function currentTool(events: readonly RuntimeEvent[], sessionId: string): CurrentTool | undefined {
  const ended = new Set<string>();
  for (let index = events.length - 1; index >= 0; index -= 1) {
    const event = events[index];
    if (event.sessionId !== sessionId) continue;
    const id = typeof event.data?.toolCallId === "string" ? event.data.toolCallId : "";
    if (event.type === "tool.end") {
      if (id) ended.add(id);
      continue;
    }
    if (event.type === "run.started" || event.type === "run.stopped" || event.type === "session.complete" || event.type === "session.failed" || event.type === "session.interrupted") return undefined;
    if (event.type !== "tool.start") continue;
    if (id && ended.has(id)) return undefined;
    const name = typeof event.data?.name === "string" ? event.data.name : "";
    if (!name) return undefined;
    const step = typeof event.data?.step === "number" ? event.data.step : undefined;
    return step === undefined ? { name } : { name, step };
  }
  return undefined;
}

/** The required checks and how many of them hold; none when the session has no required check. */
export type CheckTally = { satisfied: number; required: number };

export function checkTally(info: ChecksInfo | undefined): CheckTally | undefined {
  const required = (info?.checks ?? []).filter((check) => check.spec.required);
  if (required.length === 0) return undefined;
  return { satisfied: required.filter((check) => check.satisfied).length, required: required.length };
}

/**
 * The run's usage. `tokens` is what the provider reported; `estimatedTokens` is Core's estimate for
 * requests it did not report, kept apart and never added in.
 */
export type RunUsage = { requests: number; tokens: number; estimatedTokens: number };

/** The newest `budget.spend` of the session in the window's events (Core's running total for the run). */
export function usageFromEvents(events: readonly RuntimeEvent[], sessionId: string, runId?: string): RunUsage | undefined {
  for (let index = events.length - 1; index >= 0; index -= 1) {
    const event = events[index];
    if (event.sessionId !== sessionId) continue;
    if (event.type === "run.started") break;
    if (event.type !== "budget.spend" || (runId && event.runId !== runId)) continue;
    const requests = Number(event.data?.modelRequests) || 0;
    const tokens = Number(event.data?.knownTokens) || 0;
    const estimatedTokens = Number(event.data?.estimatedTokens) || 0;
    if (requests === 0 && tokens === 0 && estimatedTokens === 0) return undefined;
    return { requests, tokens, estimatedTokens };
  }
  return undefined;
}

/** The session's own spend in a Hub view, as Core recorded it for its latest run. */
export function usageFromHub(view: HubView | undefined, sessionId: string, runId?: string): RunUsage | undefined {
  const agent = view?.agents.find(row => row.sessionId === sessionId);
  if (runId && (agent?.runId !== runId || !agent.live)) return;
  const spend: HubSpend | undefined = agent?.spend;
  if (!spend || (spend.requests === 0 && spend.totalTokens === 0)) return undefined;
  return { requests: spend.requests, tokens: spend.totalTokens, estimatedTokens: 0 };
}

/** A short token count: 950, 18.2k, 1.4M. Token counts read the same in both languages. */
export function shortCount(value: number): string {
  if (value < 1000) return String(Math.round(value));
  const millions = value >= 1_000_000;
  const scaled = (value / (millions ? 1_000_000 : 1000)).toFixed(1).replace(/\.0$/, "");
  return `${scaled}${millions ? "M" : "k"}`;
}

/** When the session's newest run began, and how long it took once it is over, by the window's events. */
export type RunTimes = { startedAt?: number; ms?: number };

export function runTimes(events: readonly RuntimeEvent[], sessionId: string): RunTimes {
  let startedAt: number | undefined;
  let ms: number | undefined;
  for (const event of events) {
    if (event.sessionId !== sessionId) continue;
    const at = Date.parse(event.at);
    if (Number.isNaN(at)) continue;
    if (event.type === "run.started") { startedAt = at; ms = undefined; }
    else if (event.type === "run.stopped" && startedAt !== undefined) ms = at - startedAt;
  }
  return { startedAt, ms };
}
