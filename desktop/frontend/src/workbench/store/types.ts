/**
 * The two workspaces over one project (docs/desktop-2.0/DESIGN_DECISIONS.md RC-CHG-03, RC-KEEP-01):
 * Agents (sessions, tasks, review) and IDE (files, editors, terminal, debug). They share Core, the
 * project, sessions and settings; each keeps its own tabs, layout and navigation.
 */
export type WorkbenchMode = "agents" | "ide";

/** What a tab or editor shows. The workbench treats it as opaque: `kind` + `key` is the identity. */
export type ResourceRef = { kind: string; key: string };

/** Where inside the resource: a view (e.g. a thread's "changes") and an optional anchor. */
export type Position = { view?: string; anchor?: string };

export type Tab = {
  id: string;
  ref: ResourceRef;
  pinned: boolean;
  /** Positions visited inside this tab's resource; at least one entry, at most HISTORY_MAX. */
  history: Position[];
  /** Index of the current position in `history`. */
  cursor: number;
};

export type ClosedTab = { tab: Tab; index: number };

/** The Agents workspace: the title-row tabs (sessions and pages). Version 1 stored exactly this. */
export type AgentsState = {
  /** Display order: the home tab, then pinned tabs, then the rest. */
  tabs: Tab[];
  activeTabId: string;
  /** Every tab id exactly once, most recently used first. */
  mru: string[];
  /** Recently closed tabs, most recent last; at most CLOSED_MAX. */
  closed: ClosedTab[];
  /** Source of tab ids ("t1", "t2", …). */
  nextId: number;
  /**
   * The session the Agents inspector is pinned to (module-2-agents/DESIGN.md §8), or "" while it follows
   * the tab in front. A session of this project; a deleted or unknown one is dropped with its tabs.
   */
  inspectorPin: string;
};

/** The IDE's side bar views, one per activity bar entry. */
export type IdeView = "explorer" | "search" | "scm" | "debug";

/**
 * An open editor in an IDE editor group. A preview editor (a single click in a list) is replaced by
 * the next preview opened in its group; opening it for real, or keeping it, makes it permanent.
 */
export type Editor = {
  id: string;
  ref: ResourceRef;
  preview: boolean;
  /** Where the editor was last asked to reveal (a line, a hunk). */
  position: Position;
};

export type EditorGroup = {
  id: string;
  /** Display order; one editor per resource within a group (another group may show it too). */
  editors: Editor[];
  /** null exactly when the group is empty. */
  activeEditorId: string | null;
  /** Every editor id of the group exactly once, most recently used first. */
  mru: string[];
};

/** A closed editor, enough to reopen it where it was looking. */
export type ClosedEditor = { ref: ResourceRef; position: Position };

/**
 * The IDE's Agent panel (docs/desktop-2.0/module-3-ide/DESIGN.md §3): its own conversation tabs,
 * independent of the Agents title-row tabs. A conversation is a Core session; the panel only
 * remembers which ones it shows and whether it is open.
 */
export type ChatState = {
  /** Session ids in display order, each once; at most CHAT_MAX. */
  sessions: string[];
  /** The conversation in front: one of `sessions`, or "" for a new conversation. */
  active: string;
  /** Whether the panel is docked beside the editors (a window too narrow to dock shows it as a drawer, on request). */
  open: boolean;
};

/**
 * What the IDE follows (docs/desktop-2.0/module-3-ide/DESIGN.md §4.2). The intent is `pinned ?? followed`;
 * the checkout it resolves to is `IdeState.checkout`, written only from Core's answer.
 */
export type Tether = {
  /** The session most recently brought to the front in either workspace; "" before any. */
  followed: string;
  /** null: follow `followed`; "": pinned to the project checkout; else pinned to that session's checkout. */
  pinned: string | null;
};

/**
 * A checkout the IDE works on. `key` is its identity: "" for the project checkout, else the worktree's
 * absolute path, so sessions sharing a checkout share its editors. `session` is the session Core is asked
 * through (the worktree's owner; "" for the project checkout).
 */
export type Checkout = { key: string; session: string; branch: string };

export const PROJECT_CHECKOUT: Checkout = { key: "", session: "", branch: "" };

/** The editors of a checkout not in front. */
export type EditorLayout = { groups: EditorGroup[]; activeGroupId: string; closed: ClosedEditor[] };

/** Editor layouts of checkouts not in front, most recently left last; at most STASH_MAX. */
export type StashedLayout = { key: string; layout: EditorLayout };

/** The IDE workspace: its side bar view, its editor groups and its Agent panel. File tabs live here, not in the title row. */
export type IdeState = {
  view: IdeView;
  /** At least one group. These are the editors of `checkout`. */
  groups: EditorGroup[];
  activeGroupId: string;
  /** Source of editor and group ids ("e1", "g1", …), across every checkout's editors. */
  nextId: number;
  /** Recently closed editors, most recent last; at most CLOSED_MAX. */
  closed: ClosedEditor[];
  chat: ChatState;
  tether: Tether;
  checkout: Checkout;
  stash: StashedLayout[];
};

/**
 * One project's workbench: which workspace is in front and each workspace's own state. Switching mode
 * changes only `mode`; neither side's tabs, editors or history move.
 */
export type WorkbenchState = {
  version: 2;
  mode: WorkbenchMode;
  agents: AgentsState;
  ide: IdeState;
};

export const HOME_REF: ResourceRef = { kind: "home", key: "" };
export const HISTORY_MAX = 50;
export const CLOSED_MAX = 20;
export const CHAT_MAX = 8;
export const STASH_MAX = 6;

/** Actions on the Agents tabs. They apply whichever mode is in front. */
export type AgentsAction =
  | { type: "open"; ref: ResourceRef; position?: Position; background?: boolean }
  | { type: "navigate"; position: Position; tabId?: string }
  | { type: "back"; tabId?: string }
  | { type: "forward"; tabId?: string }
  | { type: "activate"; tabId: string; commit?: boolean }
  | { type: "close"; tabId: string }
  | { type: "closeOthers"; tabId: string }
  | { type: "closeToRight"; tabId: string }
  | { type: "closeAll" }
  | { type: "reopen"; valid?: (ref: ResourceRef) => boolean }
  | { type: "pin"; tabId: string }
  | { type: "unpin"; tabId: string }
  | { type: "move"; tabId: string; toIndex: number }
  | { type: "drop"; match: (ref: ResourceRef) => boolean }
  /** Pins the Agents inspector to a session; "" unpins it, so it follows the tab in front again. */
  | { type: "inspectorPin"; sessionId: string }
  /**
   * Moves tabs to another resource (a retired page that became a Settings pane): `map` names the new
   * resource and the position to show for an old one, or null to leave the tab alone. A moved tab keeps
   * its id, place and pin with a fresh history. When the new resource already has a tab, the moved one
   * gives way to it, and that tab comes forward at the position if the moved one was in front. Closed
   * tabs move too, so reopening one brings back the new resource.
   */
  | { type: "retarget"; map: (ref: ResourceRef) => { ref: ResourceRef; position: Position } | null };

/** Actions on the IDE's side bar and editor groups. */
export type IdeAction =
  | { type: "ideView"; view: IdeView }
  /**
   * Opens `ref` in the active group (or `groupId`), or brings its editor there forward. `preview`
   * defaults to false; a permanent open makes an existing preview editor permanent.
   */
  | { type: "ideOpen"; ref: ResourceRef; preview?: boolean; position?: Position; groupId?: string }
  /** `commit: false` (a Control+Tab cycle in progress) leaves the group's most-recently-used order alone. */
  | { type: "ideActivate"; editorId: string; commit?: boolean }
  /** Makes a preview editor permanent. */
  | { type: "ideKeep"; editorId: string }
  /** Closes an editor; it can come back with ideReopen. */
  | { type: "ideClose"; editorId: string }
  /** Reopens the editor closed last that is not open anywhere, in the active group, as a permanent editor. */
  | { type: "ideReopen" }
  /** Removes matching editors (a deleted file, a gone session) without asking; they cannot be reopened. */
  | { type: "ideDrop"; match: (ref: ResourceRef) => boolean }
  /**
   * Shows a session in the Agent panel and opens the panel: its tab comes forward, or a new one opens
   * at the end. With CHAT_MAX tabs open, the first one gives way. An empty id is a new conversation.
   */
  | { type: "chatOpen"; sessionId: string }
  /** Closes a conversation tab; the one to its right comes forward, else the one to its left, else a new conversation. */
  | { type: "chatClose"; sessionId: string }
  /** Removes matching conversations (deleted or unknown sessions). */
  | { type: "chatDrop"; match: (sessionId: string) => boolean }
  /** Opens or closes the panel; its conversations stay as they are. */
  | { type: "chatPanel"; open: boolean }
  /** Follows the session brought to the front (null), or pins the IDE to a checkout ("" = the project's, else a session's). */
  | { type: "ideTether"; pinned: string | null }
  /**
   * Core's answer for the tether's intent. Another checkout's editors come forward (or none, the first
   * time) and the current ones are kept for when it comes back; the same checkout only updates its
   * session and branch.
   */
  | { type: "ideCheckout"; checkout: Checkout };

export type WorkbenchAction =
  | AgentsAction
  | IdeAction
  | { type: "setMode"; mode: WorkbenchMode }
  | { type: "hydrate"; state: WorkbenchState };

export function sameRef(a: ResourceRef, b: ResourceRef): boolean {
  return a.kind === b.kind && a.key === b.key;
}

export function samePosition(a: Position, b: Position): boolean {
  return a.view === b.view && a.anchor === b.anchor;
}
