import { checkInvariants } from "./reducer";
import type { Position, Tab, WorkbenchState } from "./types";

export const STORAGE_PREFIX = "lcx-workbench:v1:";
export const STORAGE_MAX_CHARS = 256 * 1024;
export const PERSISTED_HISTORY = 20;

// Positions a little ahead of the cursor are kept so Forward still works after a reload.
const AHEAD = 5;

export function storageKey(project: string): string {
  return STORAGE_PREFIX + project;
}

/** JSON text for storage, within STORAGE_MAX_CHARS. The result always deserializes. */
export function serialize(state: WorkbenchState): string {
  let next: WorkbenchState = { ...state, tabs: state.tabs.map(windowHistory) };
  let json = JSON.stringify(next);
  const apply = (candidate: WorkbenchState) => {
    next = candidate;
    json = JSON.stringify(candidate);
  };
  const fits = () => json.length <= STORAGE_MAX_CHARS;

  if (!fits()) apply({ ...next, closed: [] });
  if (!fits()) apply({ ...next, tabs: next.tabs.map((tab) => ({ ...tab, history: [currentOf(tab)], cursor: 0 })) });
  // Only the active tab and home survive the last two stages, so the output is bounded.
  const activeId = state.activeTabId;
  if (!fits()) apply(dropFromEnd(next, (tab) => !tab.pinned && tab.id !== activeId));
  if (!fits()) apply(dropFromEnd(next, (tab) => tab.id !== activeId));
  if (!fits()) apply({ ...next, tabs: next.tabs.map((tab) => ({ ...tab, history: [{}], cursor: 0 })) });
  return json;
}

/** A valid state, or null when the text is missing, malformed, of another version or invalid. */
export function deserialize(raw: string | null): WorkbenchState | null {
  if (raw === null) return null;
  let value: unknown;
  try {
    value = JSON.parse(raw);
  } catch {
    return null;
  }
  if (!isRecord(value) || value.version !== 1) return null;

  const { tabs, activeTabId, mru, closed, nextId } = value;
  if (!Array.isArray(tabs) || typeof activeTabId !== "string" || !Array.isArray(mru) || !Array.isArray(closed)) {
    return null;
  }
  if (typeof nextId !== "number" || !Number.isInteger(nextId)) return null;

  const parsedTabs = parseList(tabs, parseTab);
  const parsedMru = parseList(mru, (id) => (typeof id === "string" ? id : null));
  const parsedClosed = parseList(closed, parseClosed);
  if (!parsedTabs || !parsedMru || !parsedClosed) return null;

  const state: WorkbenchState = {
    version: 1,
    tabs: parsedTabs,
    activeTabId,
    mru: parsedMru,
    closed: parsedClosed,
    nextId,
  };
  return checkInvariants(state).length === 0 ? state : null;
}

function windowHistory(tab: Tab): Tab {
  const end = Math.min(tab.history.length, tab.cursor + 1 + AHEAD);
  const start = Math.max(0, end - PERSISTED_HISTORY);
  return { ...tab, history: tab.history.slice(start, end), cursor: tab.cursor - start };
}

function currentOf(tab: Tab): Position {
  return tab.history[tab.cursor] ?? {};
}

function dropFromEnd(state: WorkbenchState, removable: (tab: Tab) => boolean): WorkbenchState {
  let current = state;
  let json = JSON.stringify(current);
  // Walk from the end so earlier indexes stay valid; index 0 is home and is never removed.
  for (let i = current.tabs.length - 1; i >= 1 && json.length > STORAGE_MAX_CHARS; i--) {
    const tab = current.tabs[i];
    if (!removable(tab)) continue;
    current = {
      ...current,
      tabs: current.tabs.filter((other) => other.id !== tab.id),
      mru: current.mru.filter((id) => id !== tab.id),
    };
    json = JSON.stringify(current);
  }
  return current;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function parseList<T>(items: unknown[], parse: (item: unknown) => T | null): T[] | null {
  const out: T[] = [];
  for (const item of items) {
    const parsed = parse(item);
    if (parsed === null) return null;
    out.push(parsed);
  }
  return out;
}

function parsePosition(value: unknown): Position | null {
  if (!isRecord(value)) return null;
  const position: Position = {};
  for (const field of ["view", "anchor"] as const) {
    const text = value[field];
    if (text === undefined) continue;
    if (typeof text !== "string") return null;
    position[field] = text;
  }
  return position;
}

function parseTab(value: unknown): Tab | null {
  if (!isRecord(value)) return null;
  const { id, pinned, ref, history, cursor } = value;
  if (typeof id !== "string" || typeof pinned !== "boolean") return null;
  if (!isRecord(ref) || typeof ref.kind !== "string" || typeof ref.key !== "string") return null;
  if (!Array.isArray(history) || typeof cursor !== "number" || !Number.isInteger(cursor)) return null;
  const positions = parseList(history, parsePosition);
  if (!positions) return null;
  return { id, pinned, ref: { kind: ref.kind, key: ref.key }, history: positions, cursor };
}

function parseClosed(value: unknown): { tab: Tab; index: number } | null {
  if (!isRecord(value)) return null;
  const tab = parseTab(value.tab);
  const { index } = value;
  if (!tab || typeof index !== "number" || !Number.isInteger(index)) return null;
  return { tab, index };
}
