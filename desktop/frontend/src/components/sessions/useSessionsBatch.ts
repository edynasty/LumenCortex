/*
 * All Sessions' multi-select and batch actions (module-2-agents DESIGN §3.8): the selection, the batch
 * bar's state, the keys (⌘A, Esc), and a batch run against Core through the app (one update after
 * another), reported in the app's notice with its Undo. The rules live in sessions-selection.ts.
 */
import { useEffect, useRef, useState, type KeyboardEvent, type RefObject } from "react";
import type { AppNotice } from "../../app/NoticeToast";
import type { SessionUIPatch } from "../../types";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { chordMatches, eventChord } from "../../workbench/commands/keymap";
import type { SessionsFolder, SessionsLayout } from "./sessions-model";
import type { SessionRowView } from "./session-row-view";
import {
  batchActions, batchNotice, batchPatch, batchTargets, extendByKey, NO_SELECTION, selectAll, selectionState, selectRange,
  toggleSelected, undoKind, visibleSelection, type BatchKind, type BatchResult, type SessionsSelection,
} from "./sessions-selection";

/** The app's batch update (useSessionMaintenanceActions.updateSessionsUI). */
export type UpdateSessions = (
  sessionIds: readonly string[],
  patch: SessionUIPatch,
  onProgress?: (done: number) => void,
) => Promise<BatchResult>;

type Input = {
  /** All Sessions is in front: changes of folder, layout or project clear the selection only then. */
  enabled: boolean;
  workspace: string;
  folder: SessionsFolder;
  layout: SessionsLayout;
  rows: readonly SessionRowView[];
  labels: AppCopy;
  onUpdateSessions: UpdateSessions;
  onNotice: (notice: AppNotice | null) => void;
};

export type SessionsBatch = {
  selected: ReadonlySet<string>;
  /** Selected rows the folder and search show: the only ones counted and acted on. */
  count: number;
  state: "none" | "some" | "all";
  actions: BatchKind[];
  running: { kind: BatchKind; done: number; total: number } | null;
  /** The bar replaces the page bar while there is a selection or a batch is still running. */
  showBar: boolean;
  toggle: (id: string) => void;
  range: (id: string) => void;
  extend: (focused: string, target: string) => void;
  toggleAll: () => void;
  clear: () => void;
  run: (kind: BatchKind) => void;
  /** ⌘A and Esc, on the list and on the batch bar. */
  onKeyDown: (event: KeyboardEvent<HTMLElement>) => void;
  /** The page: where the focus goes when the bar it was in goes away. */
  rootRef: RefObject<HTMLElement>;
};

const BAR = ".sessions-batch";

export function useSessionsBatch(input: Input): SessionsBatch {
  const { enabled, workspace, folder, layout, rows } = input;
  const [selection, setSelection] = useState<SessionsSelection>(NO_SELECTION);
  const [running, setRunning] = useState<SessionsBatch["running"]>(null);
  const latest = useRef(input);
  latest.current = input;
  const rootRef = useRef<HTMLElement>(null);
  // The row to focus once the bar that held the focus has gone (null: the first row).
  const refocus = useRef<{ id: string | null } | null>(null);

  // A new folder, layout or project starts with nothing selected (DESIGN §3.8). Adjusted while
  // rendering, so the bar never shows a selection the new view does not have.
  const scope = `${workspace}\n${folder}\n${layout}`;
  const [selectionScope, setSelectionScope] = useState(scope);
  if (enabled && scope !== selectionScope) {
    setSelectionScope(scope);
    setSelection(NO_SELECTION);
  }

  const chosen = visibleSelection(selection, rows);
  const count = chosen.length;
  const showBar = enabled && layout === "list" && (count > 0 || running !== null);

  useEffect(() => {
    const wanted = refocus.current;
    if (!wanted || showBar) return;
    refocus.current = null;
    const root = rootRef.current;
    if (!root) return;
    const row = wanted.id ? root.querySelector<HTMLElement>(`.sessions-row[data-session-id="${CSS.escape(wanted.id)}"]`) : null;
    (row ?? root.querySelector<HTMLElement>(".sessions-row") ?? root.querySelector<HTMLElement>(".sessions-search-input"))?.focus();
  });

  // Every change goes through here: emptying the selection from inside the bar hands the focus back to the list.
  const apply = (next: SessionsSelection) => {
    if (visibleSelection(next, rows).length === 0 && document.activeElement?.closest(BAR)) {
      refocus.current = { id: selection.cursor ?? chosen[0]?.id ?? null };
    }
    setSelection(next);
  };
  const order = () => rows.map((row) => row.id);

  const run = async (kind: BatchKind) => {
    if (running) return;
    const { targets, skipped } = batchTargets(kind, chosen);
    const at = workspace;
    const total = targets.length;
    setRunning({ kind, done: 0, total });
    const result = await latest.current.onUpdateSessions(targets, batchPatch(kind), (done) => setRunning({ kind, done, total }));
    setRunning(null);
    // A project switch mid-batch: the notice and its Undo belong to the project left behind.
    if (latest.current.workspace !== at) return;
    // Archive and Restore move the rows out of this folder, so the selection goes with them; a batch that
    // changed nothing (every row skipped or refused) leaves them where they are, and the selection stays
    // so the user can try again. Pin keeps them either way: its opposite button is the undo.
    if ((kind === "archive" || kind === "unarchive") && result.done.length > 0) {
      if (document.activeElement?.closest(BAR)) refocus.current = { id: null };
      setSelection(NO_SELECTION);
    }
    const undo = undoKind(kind);
    const { labels } = latest.current;
    latest.current.onNotice({
      text: batchNotice(kind, result, skipped.length, labels),
      action: undo && result.done.length > 0 ? { label: labels.undo, run: () => void runUndo(undo, result.done, at) } : undefined,
    });
  };

  // Undo touches only the sessions the batch changed; its progress is the notice itself.
  const runUndo = async (kind: BatchKind, sessionIds: readonly string[], at: string) => {
    const progress = (done: number) => {
      if (latest.current.workspace !== at) return;
      latest.current.onNotice({ text: latest.current.labels.sessionsBatchProgress(kind, done, sessionIds.length), busy: true });
    };
    progress(0);
    const result = await latest.current.onUpdateSessions(sessionIds, batchPatch(kind), progress);
    if (latest.current.workspace !== at) return;
    latest.current.onNotice({ text: batchNotice(kind, result, 0, latest.current.labels, true) });
  };

  const clear = () => apply(NO_SELECTION);

  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    const chord = eventChord(event.nativeEvent);
    if (chord && chordMatches("mod+a", chord)) {
      // A text field keeps its own Select All.
      if ((event.target as HTMLElement).closest('input:not([type="checkbox"]), textarea, [contenteditable="true"]')) return;
      event.preventDefault();
      event.stopPropagation();
      apply(selectAll(order()));
      return;
    }
    if (event.key === "Escape" && count > 0 && !event.nativeEvent.isComposing) {
      event.preventDefault();
      event.stopPropagation();
      clear();
    }
  };

  return {
    selected: selection.ids,
    count,
    state: selectionState(count, rows.length),
    actions: batchActions(chosen, folder),
    running,
    showBar,
    toggle: (id) => apply(toggleSelected(selection, id)),
    range: (id) => apply(selectRange(selection, order(), id)),
    extend: (focused, target) => apply(extendByKey(selection, order(), focused, target)),
    toggleAll: () => apply(count === rows.length ? NO_SELECTION : selectAll(order())),
    clear,
    run: (kind) => void run(kind),
    onKeyDown,
    rootRef,
  };
}
