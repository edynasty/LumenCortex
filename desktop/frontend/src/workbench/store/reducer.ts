import { checkIdeInvariants, initialIde, reduceIde } from "./ide-reducer";
import {
  CLOSED_MAX,
  HISTORY_MAX,
  HOME_REF,
  sameRef,
  samePosition,
  type AgentsAction,
  type AgentsState,
  type ClosedTab,
  type Position,
  type ResourceRef,
  type Tab,
  type WorkbenchAction,
  type WorkbenchState,
} from "./types";

export function initialState(): WorkbenchState {
  return { version: 2, mode: "agents", agents: initialAgents(), ide: initialIde() };
}

export function initialAgents(): AgentsState {
  return {
    tabs: [{ id: "t1", ref: { ...HOME_REF }, pinned: false, history: [{}], cursor: 0 }],
    activeTabId: "t1",
    mru: ["t1"],
    closed: [],
    nextId: 2,
    inspectorPin: "",
  };
}

export function checkInvariants(state: WorkbenchState): string[] {
  const errors: string[] = [];
  if (state.version !== 2) errors.push(`MODE-1: version ${String(state.version)}`);
  if (state.mode !== "agents" && state.mode !== "ide") errors.push(`MODE-1: unknown mode ${String(state.mode)}`);
  return [...errors, ...checkAgentsInvariants(state.agents), ...checkIdeInvariants(state.ide)];
}

export function checkAgentsInvariants(state: AgentsState): string[] {
  const errors: string[] = [];
  const { tabs } = state;
  const ids = tabs.map((tab) => tab.id);
  const homeCount = tabs.filter((tab) => isHome(tab)).length;

  if (!tabs[0] || !isHome(tabs[0])) errors.push("INV-1: tabs[0] is not the home tab");
  if (homeCount !== 1) errors.push(`INV-1: expected exactly one home tab, found ${homeCount}`);
  if (tabs.some((tab) => isHome(tab) && tab.pinned)) errors.push("INV-1: home tab is pinned");

  if (new Set(ids).size !== ids.length) errors.push("INV-2: duplicate tab id");
  tabs.forEach((tab, i) => {
    if (tabs.slice(i + 1).some((other) => sameRef(other.ref, tab.ref))) {
      errors.push(`INV-2: two tabs share ref ${tab.ref.kind}:${tab.ref.key}`);
    }
  });

  const rank = (tab: Tab) => (isHome(tab) ? 0 : tab.pinned ? 1 : 2);
  if (tabs.some((tab, i) => i > 0 && rank(tabs[i - 1]) > rank(tab))) {
    errors.push("INV-3: tabs are not ordered home, pinned, unpinned");
  }

  if (!ids.includes(state.activeTabId)) errors.push("INV-4: activeTabId is not an open tab");

  const mruSet = new Set(state.mru);
  if (state.mru.length !== ids.length || mruSet.size !== ids.length || ids.some((id) => !mruSet.has(id))) {
    errors.push("INV-5: mru is not a permutation of the tab ids");
  }

  for (const tab of tabs) {
    const length = tab.history.length;
    if (length < 1 || length > HISTORY_MAX) errors.push(`INV-6: tab ${tab.id} history length ${length}`);
    if (!Number.isInteger(tab.cursor) || tab.cursor < 0 || tab.cursor >= length) {
      errors.push(`INV-6: tab ${tab.id} cursor ${tab.cursor} out of range`);
    }
  }

  if (state.closed.length > CLOSED_MAX) errors.push(`INV-7: closed has ${state.closed.length} entries`);
  if (state.closed.some((entry) => isHome(entry.tab))) errors.push("INV-7: home tab in closed");

  for (const id of ids) {
    const match = /^t(\d+)$/.exec(id);
    if (!match) errors.push(`INV-8: malformed tab id ${id}`);
    else if (Number(match[1]) >= state.nextId) errors.push(`INV-8: nextId ${state.nextId} not above ${id}`);
  }

  if (typeof state.inspectorPin !== "string") errors.push("INV-9: inspectorPin is not a string");

  return errors;
}

export function activeTab(state: AgentsState): Tab {
  return findById(state, state.activeTabId) ?? state.tabs[0];
}

export function currentPosition(tab: Tab): Position {
  return tab.history[tab.cursor] ?? {};
}

export function findTab(state: AgentsState, ref: ResourceRef): Tab | undefined {
  return state.tabs.find((tab) => sameRef(tab.ref, ref));
}

export function canGoBack(tab: Tab): boolean {
  return tab.cursor > 0;
}

export function canGoForward(tab: Tab): boolean {
  return tab.cursor < tab.history.length - 1;
}

export function isHome(tab: Tab): boolean {
  return sameRef(tab.ref, HOME_REF);
}

/**
 * The workbench reducer. Each action changes one workspace: Agents actions the tabs, IDE actions the
 * editor groups, `setMode` only the mode. An unchanged workspace keeps its object identity. Whichever
 * workspace an action changes, a session it brings to the front becomes the one the IDE's tether
 * follows (module-3-ide/DESIGN.md §4.3); a restored state brings nothing to the front.
 */
export function reduce(state: WorkbenchState, action: WorkbenchAction): WorkbenchState {
  const next = reduceOnce(state, action);
  return action.type === "hydrate" ? next : follow(state, next);
}

function reduceOnce(state: WorkbenchState, action: WorkbenchAction): WorkbenchState {
  switch (action.type) {
    case "setMode":
      return (action.mode === "agents" || action.mode === "ide") && action.mode !== state.mode ? { ...state, mode: action.mode } : state;
    case "hydrate":
      return checkInvariants(action.state).length === 0 ? action.state : state;
    case "ideView":
    case "ideOpen":
    case "ideActivate":
    case "ideKeep":
    case "ideClose":
    case "ideReopen":
    case "ideDrop":
    case "chatOpen":
    case "chatClose":
    case "chatDrop":
    case "chatPanel":
    case "ideTether":
    case "ideCheckout": {
      const ide = reduceIde(state.ide, action);
      return ide === state.ide ? state : { ...state, ide };
    }
    default: {
      const agents = reduceAgents(state.agents, action);
      return agents === state.agents ? state : { ...state, agents };
    }
  }
}

/** The session the Agents tab in front shows, or "". */
export function frontSession(state: AgentsState): string {
  const tab = activeTab(state);
  return tab.ref.kind === "session" ? tab.ref.key : "";
}

function follow(previous: WorkbenchState, next: WorkbenchState): WorkbenchState {
  if (next === previous) return next;
  const agents = frontSession(next.agents);
  const chat = next.ide.chat.active;
  let followed = "";
  if (agents !== "" && agents !== frontSession(previous.agents)) followed = agents;
  else if (chat !== "" && chat !== previous.ide.chat.active) followed = chat;
  if (followed === "" || followed === next.ide.tether.followed) return next;
  return { ...next, ide: { ...next.ide, tether: { ...next.ide.tether, followed } } };
}

export function reduceAgents(state: AgentsState, action: AgentsAction): AgentsState {
  switch (action.type) {
    case "open":
      return open(state, action.ref, action.position, action.background === true);
    case "navigate":
      return navigate(state, action.position, action.tabId);
    case "back":
      return step(state, action.tabId, -1);
    case "forward":
      return step(state, action.tabId, 1);
    case "activate":
      return activate(state, action.tabId, action.commit !== false);
    case "close":
      return removeTabs(state, new Set([action.tabId]), true);
    case "closeOthers":
      return closeOthers(state, action.tabId);
    case "closeToRight":
      return closeToRight(state, action.tabId);
    case "closeAll":
      return removeTabs(state, idsWhere(state, (tab) => !tab.pinned), true);
    case "reopen":
      return reopen(state, action.valid);
    case "pin":
      return setPinned(state, action.tabId, true);
    case "unpin":
      return setPinned(state, action.tabId, false);
    case "move":
      return move(state, action.tabId, action.toIndex);
    case "drop":
      return drop(state, action.match);
    case "retarget":
      return retarget(state, action.map);
    case "inspectorPin":
      return state.inspectorPin === action.sessionId ? state : { ...state, inspectorPin: action.sessionId };
  }
}

function findById(state: AgentsState, id: string): Tab | undefined {
  return state.tabs.find((tab) => tab.id === id);
}

function replaceTab(state: AgentsState, next: Tab): AgentsState {
  return { ...state, tabs: state.tabs.map((tab) => (tab.id === next.id ? next : tab)) };
}

function idsWhere(state: AgentsState, predicate: (tab: Tab) => boolean): Set<string> {
  return new Set(state.tabs.filter((tab) => !isHome(tab) && predicate(tab)).map((tab) => tab.id));
}

function open(
  state: AgentsState,
  ref: ResourceRef,
  position: Position | undefined,
  background: boolean,
): AgentsState {
  const existing = findTab(state, ref);
  if (existing) {
    const focused = background ? state : activate(state, existing.id, true);
    return position ? navigate(focused, position, existing.id) : focused;
  }

  const id = `t${state.nextId}`;
  const tab: Tab = {
    id,
    ref: { ...ref },
    pinned: false,
    history: [{ ...(position ?? {}) }],
    cursor: 0,
  };
  // A background tab slots in as the second most recent so Control+Tab returns to the one you were on.
  const mru = background ? [state.mru[0], id, ...state.mru.slice(1)] : [id, ...state.mru];
  return {
    ...state,
    tabs: [...state.tabs, tab],
    mru,
    activeTabId: background ? state.activeTabId : id,
    nextId: state.nextId + 1,
  };
}

function navigate(state: AgentsState, position: Position, tabId?: string): AgentsState {
  const tab = tabId === undefined ? activeTab(state) : findById(state, tabId);
  if (!tab || samePosition(position, currentPosition(tab))) return state;

  let history = [...tab.history.slice(0, tab.cursor + 1), { ...position }];
  if (history.length > HISTORY_MAX) history = history.slice(history.length - HISTORY_MAX);
  return replaceTab(state, { ...tab, history, cursor: history.length - 1 });
}

function step(state: AgentsState, tabId: string | undefined, delta: -1 | 1): AgentsState {
  const tab = tabId === undefined ? activeTab(state) : findById(state, tabId);
  if (!tab) return state;
  const cursor = tab.cursor + delta;
  if (cursor < 0 || cursor >= tab.history.length) return state;
  return replaceTab(state, { ...tab, cursor });
}

function activate(state: AgentsState, tabId: string, commit: boolean): AgentsState {
  if (!findById(state, tabId)) return state;
  const mru = commit ? [tabId, ...state.mru.filter((id) => id !== tabId)] : state.mru;
  if (state.activeTabId === tabId && mru.every((id, i) => id === state.mru[i])) return state;
  return { ...state, activeTabId: tabId, mru };
}

/**
 * The one place tabs leave the workbench. Home is never removed. Recorded tabs keep their display
 * index so reopen can put them back; the active tab falls back to the most recently used survivor.
 */
function removeTabs(state: AgentsState, ids: ReadonlySet<string>, record: boolean): AgentsState {
  const removed: ClosedTab[] = [];
  const tabs: Tab[] = [];
  state.tabs.forEach((tab, index) => {
    if (ids.has(tab.id) && !isHome(tab)) removed.push({ tab, index });
    else tabs.push(tab);
  });
  if (removed.length === 0) return state;

  const removedIds = new Set(removed.map((entry) => entry.tab.id));
  const mru = state.mru.filter((id) => !removedIds.has(id));
  const closed = record ? trimClosed([...state.closed, ...removed]) : state.closed;
  return {
    ...state,
    tabs,
    mru,
    activeTabId: removedIds.has(state.activeTabId) ? mru[0] : state.activeTabId,
    closed,
  };
}

function trimClosed(entries: ClosedTab[]): ClosedTab[] {
  return entries.length > CLOSED_MAX ? entries.slice(entries.length - CLOSED_MAX) : entries;
}

function closeOthers(state: AgentsState, tabId: string): AgentsState {
  if (!findById(state, tabId)) return state;
  const others = idsWhere(state, (tab) => !tab.pinned && tab.id !== tabId);
  return activate(removeTabs(state, others, true), tabId, true);
}

function closeToRight(state: AgentsState, tabId: string): AgentsState {
  const index = state.tabs.findIndex((tab) => tab.id === tabId);
  if (index === -1) return state;
  const right = new Set(
    state.tabs.slice(index + 1).filter((tab) => !isHome(tab) && !tab.pinned).map((tab) => tab.id),
  );
  const next = removeTabs(state, right, true);
  return right.has(state.activeTabId) ? activate(next, tabId, true) : next;
}

function reopen(state: AgentsState, valid?: (ref: ResourceRef) => boolean): AgentsState {
  const closed = [...state.closed];
  let discarded = false;
  let picked: ClosedTab | undefined;
  for (let entry = closed.pop(); entry !== undefined; entry = closed.pop()) {
    // A thread deleted since it was closed must not come back, so it is discarded like an open duplicate.
    if (findTab(state, entry.tab.ref) || valid?.(entry.tab.ref) === false) {
      discarded = true;
      continue;
    }
    picked = entry;
    break;
  }
  if (!picked) return discarded ? { ...state, closed } : state;

  const id = `t${state.nextId}`;
  const pinnedEnd = 1 + state.tabs.filter((tab) => tab.pinned).length;
  const index = Math.max(pinnedEnd, Math.min(picked.index, state.tabs.length));
  const tab: Tab = { ...picked.tab, id, pinned: false };
  return {
    ...state,
    tabs: [...state.tabs.slice(0, index), tab, ...state.tabs.slice(index)],
    closed,
    activeTabId: id,
    mru: [id, ...state.mru],
    nextId: state.nextId + 1,
  };
}

function setPinned(state: AgentsState, tabId: string, pinned: boolean): AgentsState {
  const tab = findById(state, tabId);
  if (!tab || isHome(tab) || tab.pinned === pinned) return state;
  // Pinning appends to the pinned block and unpinning prepends to the unpinned block; both
  // are the same insertion point once the tab itself is out of the list.
  const rest = state.tabs.filter((other) => other.id !== tabId);
  const at = 1 + rest.filter((other) => other.pinned).length;
  return { ...state, tabs: [...rest.slice(0, at), { ...tab, pinned }, ...rest.slice(at)] };
}

function move(state: AgentsState, tabId: string, toIndex: number): AgentsState {
  const tab = findById(state, tabId);
  if (!tab || isHome(tab) || !Number.isFinite(toIndex)) return state;
  const rest = state.tabs.filter((other) => other.id !== tabId);
  const pinnedCount = rest.filter((other) => other.pinned).length;
  const [low, high] = tab.pinned ? [1, 1 + pinnedCount] : [1 + pinnedCount, rest.length];
  const at = Math.min(high, Math.max(low, toIndex));
  const tabs = [...rest.slice(0, at), tab, ...rest.slice(at)];
  if (tabs.every((other, i) => other.id === state.tabs[i].id)) return state;
  return { ...state, tabs };
}

/** Removes matching tabs and closed tabs without recording them; a matching pinned session unpins the inspector. */
function drop(state: AgentsState, match: (ref: ResourceRef) => boolean): AgentsState {
  const ids = idsWhere(state, (tab) => match(tab.ref));
  const closed = state.closed.filter((entry) => !match(entry.tab.ref));
  const closedChanged = closed.length !== state.closed.length;
  const unpin = state.inspectorPin !== "" && match({ kind: "session", key: state.inspectorPin });
  if (ids.size === 0 && !closedChanged && !unpin) return state;
  let next = removeTabs(state, ids, false);
  if (closedChanged) next = { ...next, closed };
  return unpin ? { ...next, inspectorPin: "" } : next;
}

function retarget(state: AgentsState, map: (ref: ResourceRef) => { ref: ResourceRef; position: Position } | null): AgentsState {
  let next = state;
  for (const tab of state.tabs) {
    const target = isHome(tab) ? null : map(tab.ref);
    if (!target || sameRef(target.ref, tab.ref)) continue;
    const holder = findTab(next, target.ref);
    if (!holder) {
      next = replaceTab(next, { ...tab, ref: { ...target.ref }, history: [{ ...target.position }], cursor: 0 });
      continue;
    }
    const wasActive = next.activeTabId === tab.id;
    next = removeTabs(next, new Set([tab.id]), false);
    if (wasActive) next = navigate(activate(next, holder.id, true), target.position, holder.id);
  }
  let closedChanged = false;
  const closed: ClosedTab[] = [];
  for (const entry of next.closed) {
    const target = map(entry.tab.ref);
    if (!target || sameRef(target.ref, entry.tab.ref)) {
      closed.push(entry);
      continue;
    }
    closedChanged = true;
    // The home tab is never closed, so an entry moved onto it is gone.
    if (sameRef(target.ref, HOME_REF)) continue;
    closed.push({ ...entry, tab: { ...entry.tab, ref: { ...target.ref }, history: [{ ...target.position }], cursor: 0 } });
  }
  return closedChanged ? { ...next, closed } : next;
}
