import { useCallback, useState, type Dispatch, type SetStateAction } from "react";

/**
 * The composer text of the thread (or of the new-thread tab, key "") being shown; each keeps its own.
 * Drafts are in memory only: nothing is persisted, and an empty draft is removed.
 */
export function useComposerDraft(key: string): readonly [string, Dispatch<SetStateAction<string>>] {
  const [drafts, setDrafts] = useState<Record<string, string>>({});

  // Bound to the key of the render that produced it, so a submit that started on one tab clears
  // that tab's draft even if the user has moved on.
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
  }, [key]);

  return [drafts[key] ?? "", setDraft] as const;
}
