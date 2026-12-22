import { useSyncExternalStore } from "react";
import { deserialize, legacyStorageKey, serialize, storageKey } from "./persistence";
import { initialState, reduce } from "./reducer";
import type { WorkbenchAction, WorkbenchState } from "./types";

export type WorkbenchStore = {
  getState(): WorkbenchState;
  dispatch(action: WorkbenchAction): void;
  subscribe(listener: () => void): () => void;
  /** Saves the current project's state, then shows `project`'s saved state (or the initial one). "" means no project: nothing is read or written. */
  load(project: string): void;
  /** Writes pending changes now. */
  flush(): void;
  project(): string;
};

type KeyValueStorage = Pick<Storage, "getItem" | "setItem"> & Partial<Pick<Storage, "removeItem">>;

function browserStorage(): KeyValueStorage | undefined {
  try {
    return typeof window === "undefined" ? undefined : window.localStorage;
  } catch {
    // Privacy modes can throw on access; the workbench then runs without persistence.
    return undefined;
  }
}

export function createWorkbenchStore(options: { storage?: KeyValueStorage; saveDelayMs?: number } = {}): WorkbenchStore {
  const storage = options.storage ?? browserStorage();
  const saveDelayMs = options.saveDelayMs ?? 300;
  const listeners = new Set<() => void>();
  let state = initialState();
  let project = "";
  let dirty = false;
  let timer: ReturnType<typeof setTimeout> | undefined;

  const notify = () => listeners.forEach((listener) => listener());

  function write() {
    clearTimeout(timer);
    timer = undefined;
    if (!dirty || !storage || project === "") return;
    dirty = false;
    try {
      storage.setItem(storageKey(project), serialize(state));
      // The version 1 copy was migrated on load; once version 2 is stored it is only dead weight
      // against the origin's storage quota.
      storage.removeItem?.(legacyStorageKey(project));
    } catch {
      // Quota or privacy failures must not break editing; the in-memory state keeps working.
    }
  }

  function read(name: string): WorkbenchState {
    try {
      return deserialize(storage?.getItem(storageKey(name)) ?? null)
        ?? deserialize(storage?.getItem(legacyStorageKey(name)) ?? null)
        ?? initialState();
    } catch {
      return initialState();
    }
  }

  return {
    getState: () => state,
    dispatch(action) {
      const next = reduce(state, action);
      if (next === state) return;
      state = next;
      if (project !== "") {
        dirty = true;
        clearTimeout(timer);
        timer = setTimeout(write, saveDelayMs);
      }
      notify();
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    load(next) {
      if (next === project) return;
      write();
      project = next;
      state = next === "" ? initialState() : read(next);
      dirty = false;
      notify();
    },
    flush: write,
    project: () => project,
  };
}

/** The app's workbench. */
export const workbench = createWorkbenchStore();

if (typeof window !== "undefined") {
  window.addEventListener("pagehide", () => workbench.flush());
}

/** The current workbench state; re-renders when it changes. */
export function useWorkbenchState(): WorkbenchState {
  return useSyncExternalStore(workbench.subscribe, workbench.getState, workbench.getState);
}
