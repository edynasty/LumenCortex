import { useCallback, useState, type Dispatch, type SetStateAction } from "react";

/** Every composer's unsent text, by workspace and thread or new conversation. */
export type ComposerDrafts = readonly [Record<string, string>, Dispatch<SetStateAction<Record<string, string>>>];

/**
 * The window's drafts, one store for every composer: a thread open both in the Agents workspace and in
 * the IDE's Agent panel has a single draft (docs/desktop-2.0/module-3-ide/DESIGN.md §3.4). Drafts are in
 * memory only: nothing is persisted, and an empty draft is removed.
 */
export function useComposerDrafts(): ComposerDrafts {
  return useState<Record<string, string>>({});
}

export function useComposerDraft(
  [drafts, setDrafts]: ComposerDrafts,
  workspace: string,
  sessionId: string,
  newDraftKey: string,
): readonly [string, Dispatch<SetStateAction<string>>] {
  // A reopened workspace recovers its drafts regardless of generation. New composers have distinct
  // slots, even if a thread happens to have the same id as one of their keys.
  const key = JSON.stringify(sessionId ? [workspace, sessionId] : [workspace, "", newDraftKey]);
  // Bound to the key of the render that produced it, so a submit that started on one thread clears
  // that thread's draft even if the user has moved on.
  const setDraft = useCallback<Dispatch<SetStateAction<string>>>((next) => {
    setDrafts((current) => {
      const previous = current[key] ?? "";
      const value = typeof next === "function" ? next(previous) : next;
      if (value === previous) return current;
      const updated = { ...current };
      if (value === "") delete updated[key];
      else updated[key] = value;
      return updated;
    });
  }, [key, setDrafts]);

  return [drafts[key] ?? "", setDraft] as const;
}
