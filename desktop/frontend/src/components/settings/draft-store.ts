/*
 * Settings drafts (docs/desktop-2.0/module-1-shell/DESIGN.md §7.3). An unsaved edit is a layer over the
 * value Core has (the baseline), held outside the components so it outlives a pane switch, an unmount,
 * closing Settings and moving between the Agents and IDE hosts. One draft per editor and project, about
 * one target (the server, skill, agent, provider, model or scope it edits); none while the edit equals
 * the baseline, so a clean editor always shows Core's current value. Memory only: quitting the app drops
 * it. A secret never enters it: an API key is saved by its own action and lives only in its input.
 *
 * Components re-render through a state bump rather than useSyncExternalStore: a store change then lands
 * in the same React batch as the controller's own state (the new baseline after a save), so clearing a
 * draft never shows the old baseline for a frame.
 */
import { useCallback, useEffect, useLayoutEffect, useReducer, useRef, useState } from "react";

export type DraftEditor = "concurrency" | "provider" | "model" | "advanced" | "agent" | "permissions" | "mcp" | "skill";

export type Draft<T = unknown> = { readonly target: string; readonly value: T; readonly revision?: string };

const SEPARATOR = "\u0000";

function createDraftStore() {
  const entries = new Map<string, Draft>();
  const listeners = new Set<() => void>();
  let version = 0;
  const emit = () => {
    version++;
    for (const listener of [...listeners]) listener();
  };
  return {
    get<T>(project: string, editor: DraftEditor): Draft<T> | undefined {
      return entries.get(project + SEPARATOR + editor) as Draft<T> | undefined;
    },
    set<T>(project: string, editor: DraftEditor, draft: Draft<T>): void {
      entries.set(project + SEPARATOR + editor, draft);
      emit();
    },
    clear(project: string, editor: DraftEditor): void {
      if (entries.delete(project + SEPARATOR + editor)) emit();
    },
    /** The editors of a project that hold a draft. */
    editors(project: string): DraftEditor[] {
      const prefix = project + SEPARATOR;
      const found: DraftEditor[] = [];
      for (const key of entries.keys()) if (key.startsWith(prefix)) found.push(key.slice(prefix.length) as DraftEditor);
      return found;
    },
    version(): number {
      return version;
    },
    subscribe(listener: () => void): () => void {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    /** Tests only: every draft of every project. */
    reset(): void {
      entries.clear();
      emit();
    },
  };
}

export const draftStore = createDraftStore();

/** Re-renders the caller on every draft change; reads go to the store directly. */
function useDraftStoreVersion(): void {
  const [, bump] = useReducer((count: number) => count + 1, 0);
  const seen = draftStore.version();
  const seenRef = useRef(seen);
  seenRef.current = seen;
  useEffect(() => {
    const unsubscribe = draftStore.subscribe(bump);
    // A change between this render and the subscription would otherwise go unseen.
    if (draftStore.version() !== seenRef.current) bump();
    return unsubscribe;
  }, []);
}

/** The editors of a project that hold a draft (the unsaved marks of the navigation and the tab). */
export function useDraftEditors(project: string): DraftEditor[] {
  useDraftStoreVersion();
  return draftStore.editors(project);
}

export type DraftState<T> = {
  /** The draft while it is about the target shown, else the baseline. */
  value: T;
  /** The editor holds a draft, about this target or another one. */
  dirty: boolean;
  /** The target the draft is about. */
  target: string | undefined;
  /** The shown draft was started against a different file or version. */
  stale: boolean;
  /** Edits the target shown; an edit back to the baseline leaves no draft. */
  set: (next: T | ((current: T) => T)) => void;
  /** False if a newer edit replaced the draft this render was showing. */
  discard: () => boolean;
};

export function useDraft<T>(options: {
  project: string;
  editor: DraftEditor;
  target: string;
  baseline: T;
  equals: (a: T, b: T) => boolean;
  /** Pin a conditional write to the baseline of the first edit, including across remounts. */
  revision?: string;
  /** False while the baseline is still loading: the draft is then never taken as caught up. */
  ready?: boolean;
}): DraftState<T> {
  useDraftStoreVersion();
  const latest = useRef(options);
  latest.current = options;
  const entry = draftStore.get<T>(options.project, options.editor);
  const forTarget = entry !== undefined && entry.target === options.target;
  // The baseline caught up with the draft (Core saved it, or another window made the same change):
  // nothing is unsaved any more. Cleared before paint, so the field never shows a stale value.
  const caughtUp = (options.ready ?? true) && forTarget && options.equals(entry.value, options.baseline);
  useLayoutEffect(() => {
    if (caughtUp) draftStore.clear(latest.current.project, latest.current.editor);
  }, [caughtUp]);

  const set = useCallback((next: T | ((current: T) => T)) => {
    const { project, editor, target, baseline, equals, revision, ready = true } = latest.current;
    const existing = draftStore.get<T>(project, editor);
    const sameTarget = existing?.target === target;
    const current = sameTarget ? existing.value : baseline;
    const resolved = typeof next === "function" ? (next as (current: T) => T)(current) : next;
    if (ready && equals(resolved, baseline)) draftStore.clear(project, editor);
    else draftStore.set(project, editor, { target, value: resolved, revision: sameTarget ? existing.revision : revision });
  }, []);
  const { project, editor } = options;
  const discard = useCallback(() => {
    // A late save receipt must not clear edits made after that submission.
    const current = draftStore.get(project, editor);
    if (current && current !== entry) return false;
    draftStore.clear(project, editor);
    return true;
  }, [project, editor, entry]);

  return {
    value: forTarget ? entry.value : options.baseline,
    dirty: entry !== undefined && !caughtUp,
    stale: forTarget && !caughtUp && entry.revision !== options.revision,
    target: entry?.target,
    set,
    discard,
  };
}

/** A question the save bar asks before an action would drop the draft. */
export type PendingSwitch = { onConfirm: () => void; onCancel: () => void };

/**
 * Guards a change of target: with a draft about another target, the save bar asks first (discard and
 * switch, or keep editing); otherwise the change runs at once.
 */
export function useSwitchGuard(draft: Pick<DraftState<unknown>, "dirty" | "target" | "discard">): {
  pending: PendingSwitch | null;
  request: (target: string, run: () => void) => void;
} {
  const [queued, setQueued] = useState<{ run: () => void } | null>(null);
  const latest = useRef(draft);
  latest.current = draft;
  const request = useCallback((target: string, run: () => void) => {
    const { dirty, target: draftTarget } = latest.current;
    if (dirty && draftTarget !== target) setQueued({ run });
    else run();
  }, []);
  const pending = queued && {
    onConfirm: () => {
      if (!latest.current.discard()) return;
      setQueued(null);
      queued.run();
    },
    onCancel: () => setQueued(null),
  };
  return { pending, request };
}

/** Structural equality for plain drafts (JSON-shaped values: no functions, dates or cycles). */
export function sameDraft(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) return true;
  if (typeof a !== "object" || typeof b !== "object" || a === null || b === null) return false;
  if (Array.isArray(a) !== Array.isArray(b)) return false;
  const left = a as Record<string, unknown>;
  const right = b as Record<string, unknown>;
  // An absent key and an undefined one are the same edit.
  const keys = new Set([...Object.keys(left), ...Object.keys(right)]);
  for (const key of keys) if (!sameDraft(left[key], right[key])) return false;
  return true;
}
