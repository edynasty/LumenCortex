/*
 * All Sessions' list selection and batch actions (module-2-agents DESIGN §3.8). Pure: the page keeps a
 * selection, the app runs the batch against Core and reports what happened; these functions decide
 * what is selected, which rows an action touches and what the notice says.
 */
import type { AppCopy } from "../../lib/i18n/app-copy";
import { sessionUI } from "../../lib/session-ui";
import type { SessionsFolder } from "./sessions-model";
import type { SessionRowView } from "./session-row-view";

/**
 * `base` is what was selected when the anchor was set: a ⇧-range replaces the previous range from the
 * same anchor instead of piling onto it, so ⇧↓ then ⇧↑ shrinks the selection again, as in Finder.
 * `cursor` is the row the last change ended on; a ⇧-arrow from any other row starts a new range there.
 */
export type SessionsSelection = {
  ids: ReadonlySet<string>;
  anchor: string | null;
  base: ReadonlySet<string>;
  cursor: string | null;
};

export const NO_SELECTION: SessionsSelection = { ids: new Set(), anchor: null, base: new Set(), cursor: null };

/** The checkbox, or ⌘-click: flips one row, which becomes the anchor of the next range. */
export function toggleSelected(selection: SessionsSelection, id: string): SessionsSelection {
  const ids = new Set(selection.ids);
  if (ids.has(id)) ids.delete(id);
  else ids.add(id);
  return { ids, anchor: id, base: ids, cursor: id };
}

/**
 * ⇧-click: everything between the anchor and `target` (in the order shown), on top of what was selected
 * before the anchor was set. Without an anchor, or with one the current rows no longer show (another
 * search), it is a plain toggle.
 */
export function selectRange(selection: SessionsSelection, order: readonly string[], target: string): SessionsSelection {
  const { anchor } = selection;
  const at = order.indexOf(target);
  const start = anchor === null ? -1 : order.indexOf(anchor);
  if (start < 0 || at < 0) return toggleSelected(selection, target);
  const ids = new Set(selection.base);
  for (const id of order.slice(Math.min(start, at), Math.max(start, at) + 1)) ids.add(id);
  return { ids, anchor, base: selection.base, cursor: target };
}

/**
 * ⇧↑ / ⇧↓ from the row in focus to the next one. Pressed again from where the last one ended, it extends
 * the same range; from any other row it anchors there, keeping what was selected (Finder).
 */
export function extendByKey(selection: SessionsSelection, order: readonly string[], focused: string, target: string): SessionsSelection {
  const continuing = selection.cursor === focused && selection.anchor !== null && order.includes(selection.anchor);
  const start = continuing ? selection : { ids: selection.ids, anchor: focused, base: selection.ids, cursor: focused };
  return selectRange(start, order, target);
}

/** ⌘A or the three-state checkbox: every row shown, no anchor. */
export function selectAll(order: readonly string[]): SessionsSelection {
  const ids = new Set(order);
  return { ids, anchor: null, base: ids, cursor: null };
}

/** The selected rows the current folder and search show, in their order: all an action ever touches. */
export function visibleSelection<T extends { id: string }>(selection: SessionsSelection, rows: readonly T[]): T[] {
  return rows.filter((row) => selection.ids.has(row.id));
}

/** The three-state checkbox over the shown rows. */
export function selectionState(selected: number, shown: number): "none" | "some" | "all" {
  if (selected === 0) return "none";
  return selected >= shown ? "all" : "some";
}

export type BatchKind = "pin" | "unpin" | "archive" | "unarchive";

/** The bar's buttons for this selection: the archive offers Restore only; elsewhere Pin (or Unpin) and Archive. */
export function batchActions(rows: readonly SessionRowView[], folder: SessionsFolder): BatchKind[] {
  if (folder === "archived") return ["unarchive"];
  const allPinned = rows.length > 0 && rows.every((row) => sessionUI(row.session).pinned);
  return [allPinned ? "unpin" : "pin", "archive"];
}

/**
 * The rows an action sends to Core, and the ones it leaves out: archiving skips a session this process
 * runs (the adapter refuses it, ErrArchiveActive); Pin and Unpin leave rows already in that state.
 */
export function batchTargets(kind: BatchKind, rows: readonly SessionRowView[]): { targets: string[]; skipped: string[] } {
  const targets: string[] = [];
  const skipped: string[] = [];
  for (const row of rows) {
    const ui = sessionUI(row.session);
    if (kind === "archive" && row.phase === "running") skipped.push(row.id);
    else if (kind === "pin" && ui.pinned) continue;
    else if (kind === "unpin" && !ui.pinned) continue;
    else targets.push(row.id);
  }
  return { targets, skipped };
}

/** The patch one action writes; Undo writes the opposite one to the sessions it changed. */
export function batchPatch(kind: BatchKind): { pinned: boolean } | { archived: boolean } {
  switch (kind) {
    case "pin": return { pinned: true };
    case "unpin": return { pinned: false };
    case "archive": return { archived: true };
    case "unarchive": return { archived: false };
  }
}

/** What Core did with a batch: the sessions it changed, and the ones it refused with its reason. */
export type BatchResult = { done: string[]; failed: { id: string; error: string }[] };

/** Archive and Restore undo each other; Pin's undo is the bar's Unpin, already on screen. */
export function undoKind(kind: BatchKind): BatchKind | null {
  if (kind === "archive") return "unarchive";
  if (kind === "unarchive") return "archive";
  return null;
}

/**
 * The notice after a batch (DESIGN §3.8): what changed, what was skipped because it runs here, and what
 * Core refused, with Core's first reason. `undo` marks the notice after an Undo, which reads "restored"
 * and "archived again" rather than repeating the action's own words.
 */
export function batchNotice(kind: BatchKind, result: BatchResult, skipped: number, labels: AppCopy, undo = false): string {
  const done = result.done.length;
  const parts = [undo ? labels.sessionsBatchUndone(kind, done) : labels.sessionsBatchDone(kind, done)];
  if (skipped > 0) parts.push(labels.sessionsBatchSkipped(skipped));
  let text = parts.join(labels.sessionsBatchAnd);
  if (result.failed.length > 0) {
    const reasons = new Set(result.failed.map((item) => item.error));
    text += labels.sessionsBatchBut + labels.sessionsBatchFailed(kind, result.failed.length, result.failed[0].error, reasons.size > 1);
  }
  return text;
}
