/**
 * What a session's Notebook view held when the user left it (module-2-agents DESIGN §15.4): the
 * notebook that was open and the cell text not yet saved to Core. The view is one of a session tab's
 * views, so switching to the conversation unmounts it; coming back shows the same notebook with the
 * same unsaved text, as an editor tab keeps a dirty buffer. Core still owns the document: only text
 * the user typed and Core has not accepted lives here.
 *
 * Bounded: the most recently left MAX_SESSIONS sessions. Evicting prefers a session with no unsaved
 * text; only when every entry holds some does the oldest go.
 */
export type NotebookViewMemory = { notebookId: string; drafts: Record<string, string> };

export const MAX_SESSIONS = 32;
const memory = new Map<string, NotebookViewMemory>();

export function recallNotebookView(sessionId: string): NotebookViewMemory | undefined {
  return memory.get(sessionId);
}

export function rememberNotebookView(sessionId: string, value: NotebookViewMemory): void {
  memory.delete(sessionId);
  memory.set(sessionId, { notebookId: value.notebookId, drafts: { ...value.drafts } });
  while (memory.size > MAX_SESSIONS) {
    let victim: string | undefined;
    for (const [key, entry] of memory) {
      if (Object.keys(entry.drafts).length === 0) {
        victim = key;
        break;
      }
    }
    memory.delete(victim ?? memory.keys().next().value!);
  }
}

/**
 * Core accepted `source` for one cell: that text is no longer unsaved. Called by the save itself, so
 * a save that lands after the view unmounted does not leave its text behind as a draft that would
 * later be written over a newer version of the cell.
 */
export function settleNotebookDraft(sessionId: string, notebookId: string, cellId: string, source: string): void {
  const entry = memory.get(sessionId);
  if (!entry || entry.notebookId !== notebookId || entry.drafts[cellId] !== source) return;
  const { [cellId]: _saved, ...rest } = entry.drafts;
  entry.drafts = rest;
}

/** Tests only. */
export function clearNotebookViewMemory(): void {
  memory.clear();
}
