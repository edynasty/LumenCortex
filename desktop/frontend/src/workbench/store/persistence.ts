import { IDE_VIEWS, initialChat, initialIde } from "./ide-reducer";
import { checkInvariants } from "./reducer";
import type { AgentsState, ChatState, Checkout, ClosedEditor, ClosedTab, Editor, EditorGroup, IdeState, IdeView, Position, StashedLayout, Tab, Tether, WorkbenchMode, WorkbenchState } from "./types";

export const STORAGE_PREFIX = "lcx-workbench:v2:";
/** Version 1 (Agents tabs only). Read once per project, migrated, then removed. */
export const LEGACY_STORAGE_PREFIX = "lcx-workbench:v1:";
export const STORAGE_MAX_CHARS = 256 * 1024;
export const PERSISTED_HISTORY = 20;

// Positions a little ahead of the cursor are kept so Forward still works after a reload.
const AHEAD = 5;

export function storageKey(project: string): string {
  return STORAGE_PREFIX + project;
}

export function legacyStorageKey(project: string): string {
  return LEGACY_STORAGE_PREFIX + project;
}

/** JSON text for storage, within STORAGE_MAX_CHARS. The result always deserializes. */
export function serialize(state: WorkbenchState): string {
  let next: WorkbenchState = { ...state, agents: { ...state.agents, tabs: state.agents.tabs.map(windowHistory) } };
  let json = JSON.stringify(next);
  const apply = (agents: AgentsState, ide: IdeState = next.ide) => {
    next = { ...next, agents, ide };
    json = JSON.stringify(next);
  };
  const fits = () => json.length <= STORAGE_MAX_CHARS;
  const agents = () => next.agents;

  if (!fits()) apply({ ...agents(), closed: [] }, { ...next.ide, closed: [] });
  // Other checkouts' editors before anything of the checkout in front.
  if (!fits()) apply(agents(), { ...next.ide, stash: [] });
  if (!fits()) apply(agents(), { ...next.ide, groups: next.ide.groups.map((group) => ({ ...group, editors: group.editors.map((editor) => ({ ...editor, position: {} })) })) });
  if (!fits()) apply({ ...agents(), tabs: agents().tabs.map((tab) => ({ ...tab, history: [currentOf(tab)], cursor: 0 })) });
  // Only the active tab and home survive the next two stages, so the output is bounded.
  const activeId = state.agents.activeTabId;
  if (!fits()) apply(dropFromEnd(next, (tab) => !tab.pinned && tab.id !== activeId));
  if (!fits()) apply(dropFromEnd(next, (tab) => tab.id !== activeId));
  if (!fits()) apply(agents(), { ...initialIde(), view: next.ide.view, tether: next.ide.tether, checkout: next.ide.checkout });
  if (!fits()) apply({ ...agents(), tabs: agents().tabs.map((tab) => ({ ...tab, history: [{}], cursor: 0 })) });
  return json;
}

/**
 * A valid state, or null when the text is missing, malformed, of an unknown version or invalid.
 * Version 1 becomes the Agents workspace of version 2, in front, beside an empty IDE.
 */
export function deserialize(raw: string | null): WorkbenchState | null {
  if (raw === null) return null;
  let value: unknown;
  try {
    value = JSON.parse(raw);
  } catch {
    return null;
  }
  if (!isRecord(value)) return null;

  let state: WorkbenchState | null = null;
  if (value.version === 1) {
    const agents = parseAgents(value);
    state = agents && { version: 2, mode: "agents", agents, ide: initialIde() };
  } else if (value.version === 2) {
    const mode = parseMode(value.mode);
    const agents = isRecord(value.agents) ? parseAgents(value.agents) : null;
    const ide = isRecord(value.ide) ? parseIde(value.ide) : null;
    state = mode && agents && ide && { version: 2, mode, agents, ide };
  }
  return state && checkInvariants(state).length === 0 ? state : null;
}

function windowHistory(tab: Tab): Tab {
  const end = Math.min(tab.history.length, tab.cursor + 1 + AHEAD);
  const start = Math.max(0, end - PERSISTED_HISTORY);
  return { ...tab, history: tab.history.slice(start, end), cursor: tab.cursor - start };
}

function currentOf(tab: Tab): Position {
  return tab.history[tab.cursor] ?? {};
}

function dropFromEnd(state: WorkbenchState, removable: (tab: Tab) => boolean): AgentsState {
  let current = state;
  let json = JSON.stringify(current);
  // Walk from the end so earlier indexes stay valid; index 0 is home and is never removed.
  for (let i = current.agents.tabs.length - 1; i >= 1 && json.length > STORAGE_MAX_CHARS; i--) {
    const tab = current.agents.tabs[i];
    if (!removable(tab)) continue;
    current = {
      ...current,
      agents: {
        ...current.agents,
        tabs: current.agents.tabs.filter((other) => other.id !== tab.id),
        mru: current.agents.mru.filter((id) => id !== tab.id),
      },
    };
    json = JSON.stringify(current);
  }
  return current.agents;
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

function parseMode(value: unknown): WorkbenchMode | null {
  return value === "agents" || value === "ide" ? value : null;
}

function parseId(value: unknown): string | null {
  return typeof value === "string" ? value : null;
}

function parseAgents(value: Record<string, unknown>): AgentsState | null {
  // A state saved before the inspector could be pinned (version 1, early version 2) has no pin: it follows the tab in front.
  const { tabs, activeTabId, mru, closed, nextId, inspectorPin } = value;
  if (!Array.isArray(tabs) || typeof activeTabId !== "string" || !Array.isArray(mru) || !Array.isArray(closed)) {
    return null;
  }
  if (typeof nextId !== "number" || !Number.isInteger(nextId)) return null;
  // A pin is only a preference about which session the inspector names: a value that cannot be read
  // is dropped on its own (the inspector follows the tab in front) rather than discarding the user's
  // tabs, their closed history and the IDE with it.
  const pin = typeof inspectorPin === "string" ? inspectorPin : "";

  const parsedTabs = parseList(tabs, parseTab);
  const parsedMru = parseList(mru, parseId);
  const parsedClosed = parseList(closed, parseClosed);
  if (!parsedTabs || !parsedMru || !parsedClosed) return null;
  return { tabs: parsedTabs, activeTabId, mru: parsedMru, closed: parsedClosed, nextId, inspectorPin: pin };
}

function parseIde(value: Record<string, unknown>): IdeState | null {
  const { view, groups, activeGroupId, nextId } = value;
  if (!IDE_VIEWS.includes(view as IdeView) || !Array.isArray(groups) || typeof activeGroupId !== "string") return null;
  if (typeof nextId !== "number" || !Number.isInteger(nextId)) return null;
  const parsedGroups = parseList(groups, parseGroup);
  // Saved before closed editors were remembered: none.
  const closed = value.closed === undefined ? [] : Array.isArray(value.closed) ? parseList(value.closed, parseClosedEditor) : null;
  // Saved before the Agent panel existed: no conversations.
  const chat = value.chat === undefined ? initialChat() : parseChat(value.chat);
  // Saved before the tether existed: following, on the project checkout, nothing stashed.
  const fresh = initialIde();
  const tether = value.tether === undefined ? fresh.tether : parseTether(value.tether);
  const checkout = value.checkout === undefined ? fresh.checkout : parseCheckout(value.checkout);
  const stash = value.stash === undefined ? [] : Array.isArray(value.stash) ? parseList(value.stash, parseStashed) : null;
  if (!parsedGroups || !closed || !chat || !tether || !checkout || !stash) return null;
  return { view: view as IdeView, groups: parsedGroups, activeGroupId, nextId, closed, chat, tether, checkout, stash };
}

function parseTether(value: unknown): Tether | null {
  if (!isRecord(value) || typeof value.followed !== "string") return null;
  const { pinned } = value;
  return pinned === null || typeof pinned === "string" ? { followed: value.followed, pinned } : null;
}

function parseCheckout(value: unknown): Checkout | null {
  if (!isRecord(value) || typeof value.key !== "string" || typeof value.session !== "string" || typeof value.branch !== "string") return null;
  return { key: value.key, session: value.session, branch: value.branch };
}

function parseStashed(value: unknown): StashedLayout | null {
  if (!isRecord(value) || typeof value.key !== "string" || !isRecord(value.layout)) return null;
  const { groups, activeGroupId, closed } = value.layout;
  if (!Array.isArray(groups) || typeof activeGroupId !== "string" || !Array.isArray(closed)) return null;
  const parsedGroups = parseList(groups, parseGroup);
  const parsedClosed = parseList(closed, parseClosedEditor);
  return parsedGroups && parsedClosed && { key: value.key, layout: { groups: parsedGroups, activeGroupId, closed: parsedClosed } };
}

function parseChat(value: unknown): ChatState | null {
  if (!isRecord(value) || !Array.isArray(value.sessions) || typeof value.active !== "string" || typeof value.open !== "boolean") return null;
  const sessions = parseList(value.sessions, parseId);
  return sessions && { sessions, active: value.active, open: value.open };
}

function parseClosedEditor(value: unknown): ClosedEditor | null {
  if (!isRecord(value)) return null;
  const { ref } = value;
  const position = parsePosition(value.position);
  if (!position || !isRecord(ref) || typeof ref.kind !== "string" || typeof ref.key !== "string") return null;
  return { ref: { kind: ref.kind, key: ref.key }, position };
}

function parseGroup(value: unknown): EditorGroup | null {
  if (!isRecord(value)) return null;
  const { id, editors, activeEditorId, mru } = value;
  if (typeof id !== "string" || !Array.isArray(editors) || !Array.isArray(mru)) return null;
  if (activeEditorId !== null && typeof activeEditorId !== "string") return null;
  const parsedEditors = parseList(editors, parseEditor);
  const parsedMru = parseList(mru, parseId);
  if (!parsedEditors || !parsedMru) return null;
  return { id, editors: parsedEditors, activeEditorId, mru: parsedMru };
}

function parseEditor(value: unknown): Editor | null {
  if (!isRecord(value)) return null;
  const { id, ref, preview } = value;
  const position = parsePosition(value.position);
  if (typeof id !== "string" || typeof preview !== "boolean" || !position) return null;
  if (!isRecord(ref) || typeof ref.kind !== "string" || typeof ref.key !== "string") return null;
  return { id, ref: { kind: ref.kind, key: ref.key }, preview, position };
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

function parseClosed(value: unknown): ClosedTab | null {
  if (!isRecord(value)) return null;
  const tab = parseTab(value.tab);
  const { index } = value;
  if (!tab || typeof index !== "number" || !Number.isInteger(index)) return null;
  return { tab, index };
}
