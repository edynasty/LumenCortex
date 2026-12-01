/*
 * Where the cursor is in each editor group's code editor (WORKBENCH_EXTENSION_DESIGN.md §4.4, DT-01e).
 * CodeView writes it as the cursor moves; the IDE status bar's one item reads it through
 * useSyncExternalStore. It lives outside the workbench store so a moving cursor re-renders that item
 * and nothing else: not the shell, not the editor groups.
 */
import { useSyncExternalStore } from "react";

export type EditorCursor = { line: number; column: number };

const cursors = new Map<string, EditorCursor>();
const listeners = new Set<() => void>();

function notify() {
  for (const listener of listeners) listener();
}

/** The cursor of a group's code editor; null when the group stops showing a file in one. */
export function setEditorCursor(groupId: string, cursor: EditorCursor | null): void {
  const current = cursors.get(groupId);
  if (cursor === null) {
    if (!current) return;
    cursors.delete(groupId);
  } else {
    if (current && current.line === cursor.line && current.column === cursor.column) return;
    cursors.set(groupId, cursor);
  }
  notify();
}

export function editorCursor(groupId: string): EditorCursor | undefined {
  return cursors.get(groupId);
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** The cursor of a group's code editor, re-rendering the caller only when it changes. */
export function useEditorCursor(groupId: string): EditorCursor | undefined {
  return useSyncExternalStore(subscribe, () => cursors.get(groupId));
}
