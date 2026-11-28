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

/** A cell's text Core has accepted, whoever saved it and whether its view is still on screen. */
export type SettledDraft = { sessionId: string; notebookId: string; cellId: string; source: string };

export const MAX_SESSIONS = 32;
const memory = new Map<string, NotebookViewMemory>();
const settled = new Set<(draft: SettledDraft) => void>();

export function recallNotebookView(sessionId: string): NotebookViewMemory | undefined {
  return memory.get(sessionId);
}

/**
 * Watch for text Core accepted. A save can finish after its own view unmounted and another view of
 * the same session mounted (⌘[ and ⌘] while it was in flight): that page loaded the draft from the
 * memory and its state would still call the saved text unsaved, so a later blur would write it again
 * over whatever Core holds by then. The notification lets the live page drop it at the same moment.
 */
export function onNotebookDraftSettled(listener: (draft: SettledDraft) => void): () => void {
  settled.add(listener);
  return () => { settled.delete(listener); };
}

export function rememberNotebookView(sessionId: string, value: NotebookViewMemory): void {
  memory.delete(sessionId);
  memory.set(sessionId, { notebookId: value.notebookId, drafts: { ...value.drafts } });
  while (memory.size > MAX_SESSIONS) {
    // The entry just stored is never the victim: it is the one the user is on, and the bound exists
    // to make room for it. The oldest entry without unsaved text goes first; when every older entry
    // holds some, the oldest goes.
    let victim: string | undefined;
    for (const [key, entry] of memory) {
      if (key === sessionId) continue;
      if (Object.keys(entry.drafts).length === 0) {
        victim = key;
        break;
      }
    }
    if (victim === undefined) {
      for (const key of memory.keys()) {
        if (key === sessionId) continue;
        victim = key;
        break;
      }
    }
    if (victim === undefined) return;
    memory.delete(victim);
  }
}

/**
 * Core accepted `source` for one cell: that text is no longer unsaved. Called by the save itself, so
 * a save that lands after the view unmounted does not leave its text behind as a draft that would
 * later be written over a newer version of the cell.
 */
export function settleNotebookDraft(sessionId: string, notebookId: string, cellId: string, source: string): void {
  const entry = memory.get(sessionId);
  if (entry && entry.notebookId === notebookId && entry.drafts[cellId] === source) {
    const { [cellId]: _saved, ...rest } = entry.drafts;
    entry.drafts = rest;
  }
  for (const listener of settled) listener({ sessionId, notebookId, cellId, source });
}

/** Tests only. */
export function clearNotebookViewMemory(): void {
  memory.clear();
}
