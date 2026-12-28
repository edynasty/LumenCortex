/*
 * Agent pause points (module-4-debug DESIGN §2.2–§2.5): where a session's runs stop, kept on this
 * machine per session because Core keeps a run's breakpoints only for that run. Every run Desktop
 * starts for a session carries its pause points and, once, "pause when the next turn starts".
 * Runs Core starts itself (a sub-agent, a Hub retry) do not; the Timeline offers to apply them.
 *
 * The store is cached by its raw text, like lib/rail-plugins.ts, so a test or another window that
 * rewrites the key is observed without an extra subscription.
 */
import { useSyncExternalStore } from "react";
import { bridge } from "./bridge";
import type { AgentConfig, AgentDebugBreakpoint, StartOutcome, WorkspaceState } from "../types";

/** Core's boundary events (internal/agent/debug_control.go ValidDebugEvent), in the order a run meets them. */
export const AGENT_DEBUG_EVENTS = [
  "BeforeModelCall",
  "AfterModelCall",
  "BeforeToolCall",
  "AfterToolCall",
  "ToolFailure",
  "PermissionDenied",
  "BeforeSubagentStart",
  "AfterSubagentEnd",
  "WorkflowTransition",
  "BeforeDelivery",
] as const;
export type AgentDebugEvent = (typeof AGENT_DEBUG_EVENTS)[number];

/** The boundaries that name a tool, so a pause point there can be narrowed to one. */
export const TOOL_EVENTS: ReadonlySet<string> = new Set(["BeforeToolCall", "AfterToolCall", "ToolFailure", "PermissionDenied"]);

/** Core's ceiling on one run's breakpoints. */
export const MAX_PAUSE_POINTS = 64;
/** Sessions remembered; the least recently used is dropped first. */
export const MAX_PLAN_SESSIONS = 64;
const MAX_TEXT = 128;

export type PausePoint = { id: string; event: AgentDebugEvent; tool?: string; enabled: boolean };
export type PausePlan = { points: PausePoint[]; pauseNext: boolean };
type StoredPlan = PausePlan & { usedAt: number };
type Stored = Record<string, StoredPlan>;

const KEY = "lcx-agent-debug";
const EMPTY: PausePlan = { points: [], pauseNext: false };
const listeners = new Set<() => void>();
let cachedRaw: string | null = null;
let cached: Stored = {};

function isEvent(value: unknown): value is AgentDebugEvent {
  return typeof value === "string" && (AGENT_DEBUG_EVENTS as readonly string[]).includes(value);
}

function parsePoints(value: unknown): PausePoint[] {
  if (!Array.isArray(value)) return [];
  const ids = new Set<string>();
  const points: PausePoint[] = [];
  for (const item of value) {
    if (!item || typeof item !== "object") continue;
    const row = item as Record<string, unknown>;
    const id = row.id;
    if (typeof id !== "string" || !id || id.length > MAX_TEXT || ids.has(id) || !isEvent(row.event)) continue;
    const tool = typeof row.tool === "string" && row.tool && row.tool.length <= MAX_TEXT && TOOL_EVENTS.has(row.event) ? row.tool : undefined;
    ids.add(id);
    points.push({ id, event: row.event, ...(tool ? { tool } : {}), enabled: row.enabled !== false });
    if (points.length === MAX_PAUSE_POINTS) break;
  }
  return points;
}

function parse(raw: string): Stored {
  if (!raw) return {};
  try {
    const value: unknown = JSON.parse(raw);
    if (!value || typeof value !== "object" || Array.isArray(value)) return {};
    const out: Stored = {};
    for (const [sessionId, entry] of Object.entries(value as Record<string, unknown>)) {
      if (!sessionId || !entry || typeof entry !== "object") continue;
      const row = entry as Record<string, unknown>;
      const plan: StoredPlan = {
        points: parsePoints(row.points),
        pauseNext: row.pauseNext === true,
        usedAt: typeof row.usedAt === "number" && Number.isFinite(row.usedAt) ? row.usedAt : 0,
      };
      if (plan.points.length || plan.pauseNext) out[sessionId] = plan;
    }
    return out;
  } catch {
    return {};
  }
}

function readRaw(): string {
  try {
    return localStorage.getItem(KEY) ?? "";
  } catch {
    return "";
  }
}

function stored(): Stored {
  const raw = readRaw();
  if (raw !== cachedRaw) {
    cachedRaw = raw;
    cached = parse(raw);
  }
  return cached;
}

function write(next: Stored) {
  const sessions = Object.entries(next)
    .filter(([, plan]) => plan.points.length || plan.pauseNext)
    .sort((a, b) => b[1].usedAt - a[1].usedAt)
    .slice(0, MAX_PLAN_SESSIONS);
  try {
    localStorage.setItem(KEY, JSON.stringify(Object.fromEntries(sessions)));
  } catch {
    // Storage may be unavailable; the plan then lasts only as long as this window's cache.
    cachedRaw = null;
    cached = Object.fromEntries(sessions);
  }
  listeners.forEach((listener) => listener());
}

function update(sessionId: string, change: (plan: PausePlan) => PausePlan) {
  if (!sessionId) return;
  const all = stored();
  const next = change(all[sessionId] ?? EMPTY);
  write({ ...all, [sessionId]: { points: next.points.slice(0, MAX_PAUSE_POINTS), pauseNext: next.pauseNext, usedAt: Date.now() } });
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function pausePlan(sessionId: string): PausePlan {
  return stored()[sessionId] ?? EMPTY;
}

/** The session's pause plan, re-rendering when it changes. */
export function usePausePlan(sessionId: string): PausePlan {
  return useSyncExternalStore(subscribe, () => pausePlan(sessionId), () => EMPTY);
}

export function setPausePoints(sessionId: string, points: PausePoint[]) {
  update(sessionId, (plan) => ({ ...plan, points }));
}

export function setPauseNext(sessionId: string, pauseNext: boolean) {
  update(sessionId, (plan) => ({ ...plan, pauseNext }));
}

/** A deleted session's plan goes with it (DESIGN §2.3). */
export function forgetPausePlans(sessionIds: string[]) {
  const all = stored();
  if (!sessionIds.some((id) => id in all)) return;
  const next = { ...all };
  for (const id of sessionIds) delete next[id];
  write(next);
}

export function newPausePointId(): string {
  return `pp-${crypto.randomUUID()}`;
}

/** The plan as Core's breakpoint table: every point, its enabled flag included. */
export function breakpointsOf(points: PausePoint[]): AgentDebugBreakpoint[] {
  return points.map((point) => ({ id: point.id, event: point.event, enabled: point.enabled, ...(point.tool ? { tool: point.tool } : {}) }));
}

/**
 * Whether the run stops where the saved plan says: the same enabled points, in any order. A disabled
 * point stops nothing, so one present on a side only is no difference; a point with Core fields
 * Desktop never sets (once, agent, conditions) stops elsewhere, so it is one.
 */
export function sameBreakpoints(points: PausePoint[], table: AgentDebugBreakpoint[]): boolean {
  const key = (row: { id: string; event: string; tool?: string }) => `${row.id}\u0000${row.event}\u0000${row.tool ?? ""}`;
  const saved = new Set(points.filter((point) => point.enabled).map(key));
  const live = table.filter((row) => row.enabled);
  if (live.length !== saved.size) return false;
  return live.every((row) => !row.once && !row.agent && !(row.conditions && Object.keys(row.conditions).length) && saved.has(key(row)));
}

/** The config a Desktop-started run of the session goes out with: its pause points and, once, pause at start. */
export function withRunDebug(sessionId: string, config: AgentConfig): AgentConfig {
  if (config.harness && config.harness !== "lcx") return config;
  const plan = pausePlan(sessionId);
  if (!plan.points.length && !plan.pauseNext) return config;
  return {
    ...config,
    debug: {
      ...(plan.pauseNext ? { pauseOnStart: true } : {}),
      ...(plan.points.length ? { breakpoints: breakpointsOf(plan.points) } : {}),
    },
  };
}

// "Pause when the next turn starts" is one turn's intent: it turns off once a run took it.
function started(sessionId: string, config: AgentConfig) {
  if (config.debug?.pauseOnStart) setPauseNext(sessionId, false);
}

/** Starts a run of the session with its pause plan. Every Desktop start goes through here. */
export async function startAgentRun(sessionId: string, config: AgentConfig): Promise<StartOutcome> {
  const sent = withRunDebug(sessionId, config);
  const outcome = await bridge.startAgent(sessionId, sent);
  started(sessionId, sent);
  return outcome;
}

/** Continues the session with a new turn, with its pause plan. Every Desktop continue goes through here. */
export async function continueAgentRun(sessionId: string, content: string, config: AgentConfig): Promise<StartOutcome> {
  const sent = withRunDebug(sessionId, config);
  const outcome = await bridge.continueAgent(sessionId, content, sent);
  started(sessionId, sent);
  return outcome;
}

/**
 * The workspace state after a Start: the started session's row is the one read after the Start when Core
 * answered it; otherwise the state's own row stands (the Start is never sent again to obtain one).
 */
export function withStartedRow(state: WorkspaceState, outcome: StartOutcome): WorkspaceState {
  const row = outcome.session;
  if (!row) return state;
  return { ...state, sessions: state.sessions.map((item) => item.id === row.id ? row : item) };
}
