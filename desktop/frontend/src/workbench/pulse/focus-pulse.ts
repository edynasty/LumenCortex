/*
 * Focus Pulse (docs/desktop-2.0/DESIGN_DECISIONS.md RC-NEW-05, LC-D06): what needs the person in the
 * workspace they are not looking at. Sources report items as plain data; the mode switch shows the
 * summary on the other mode's segment as a count plus the most urgent item's shape. Never colour
 * alone, never a blink: a badge that changes only when the set of waiting items changes.
 */
import { sessionPhase, type SessionPhase } from "../../lib/session-phase";
import type { WorkbenchMode } from "../store/types";

export type PulseKind = "approval" | "failed" | "blocked" | "breakpoint" | "ready";

/** Most urgent first. The badge shows the first kind present; the accessible text lists every kind. */
export const PULSE_ORDER: readonly PulseKind[] = ["approval", "failed", "blocked", "breakpoint", "ready"];

export type PulseItem = {
  /** Stable identity of what is waiting (a session id, a debug session id). */
  id: string;
  kind: PulseKind;
  /** The workspace that can act on it. */
  mode: WorkbenchMode;
  title: string;
};

export type ModePulse = {
  total: number;
  /** The most urgent kind present: the badge's shape. */
  top: PulseKind;
  counts: Record<PulseKind, number>;
  /** Most urgent first; within a kind, in the order the sources reported them. */
  items: PulseItem[];
  /**
   * Changes exactly when the set of waiting items (id and kind) changes, so a view can mark the badge
   * once for a new arrival without re-marking it on every render.
   */
  signature: string;
};

export function summarizePulse(items: readonly PulseItem[], mode: WorkbenchMode): ModePulse | null {
  const mine = items.filter((item) => item.mode === mode);
  if (mine.length === 0) return null;
  const counts: Record<PulseKind, number> = { approval: 0, failed: 0, blocked: 0, breakpoint: 0, ready: 0 };
  for (const item of mine) counts[item.kind] += 1;
  const rank = (kind: PulseKind) => PULSE_ORDER.indexOf(kind);
  // Array.prototype.sort is stable, so items of one kind keep the sources' order.
  const sorted = [...mine].sort((a, b) => rank(a.kind) - rank(b.kind));
  const signature = sorted.map((item) => `${item.kind}:${item.id}`).sort().join("|");
  return { total: mine.length, top: sorted[0].kind, counts, items: sorted, signature };
}

/** A thread as the Agents workspace lists it: enough to say whether, and why, it needs the person. */
export type PulseThread = { id: string; title: string; status: string; active: boolean };

const PHASE_PULSE: Partial<Record<SessionPhase, PulseKind>> = { gate: "approval", failed: "failed", interrupted: "blocked" };

/**
 * The Agents workspace's items: threads stopped at an approval gate, failed, or interrupted. Running
 * threads are not waiting for anyone. The phase is the one the sidebar files by (module-2-agents
 * DESIGN §2), so the badge and its "needs you" list always agree.
 */
export function agentPulseItems(threads: readonly PulseThread[]): PulseItem[] {
  const items: PulseItem[] = [];
  for (const thread of threads) {
    const kind = PHASE_PULSE[sessionPhase(thread.status, thread.active)];
    if (kind) items.push({ id: thread.id, kind, mode: "agents", title: thread.title });
  }
  return items;
}
