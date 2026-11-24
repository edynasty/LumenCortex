/** What a tab shows. The workbench treats it as opaque: `kind` + `key` is the identity. */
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

export type WorkbenchState = {
  version: 1;
  /** Display order: the home tab, then pinned tabs, then the rest. */
  tabs: Tab[];
  activeTabId: string;
  /** Every tab id exactly once, most recently used first. */
  mru: string[];
  /** Recently closed tabs, most recent last; at most CLOSED_MAX. */
  closed: ClosedTab[];
  /** Source of tab ids ("t1", "t2", …). */
  nextId: number;
};

export const HOME_REF: ResourceRef = { kind: "home", key: "" };
export const HISTORY_MAX = 50;
export const CLOSED_MAX = 20;

export type WorkbenchAction =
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
  | { type: "hydrate"; state: WorkbenchState };

export function sameRef(a: ResourceRef, b: ResourceRef): boolean {
  return a.kind === b.kind && a.key === b.key;
}

export function samePosition(a: Position, b: Position): boolean {
  return a.view === b.view && a.anchor === b.anchor;
}
