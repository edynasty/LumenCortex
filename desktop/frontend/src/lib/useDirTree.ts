import { useCallback, useEffect, useRef, useState } from "react";
import type { DirListing } from "../types";
import { bridge } from "./bridge";

type TreeState = {
  listings: Record<string, DirListing>;
  loading: Record<string, boolean>;
  errors: Record<string, string>;
  expanded: Record<string, boolean>;
};

const empty: TreeState = { listings: {}, loading: {}, errors: {}, expanded: {} };

export type DirTree = Readonly<TreeState> & {
  toggle: (path: string) => void;
  setExpanded: (path: string, open: boolean) => void;
  /** Folds every directory. */
  collapseAll: () => void;
  /** Drops every listing, keeps expansion choices and re-reads the visible open branches. */
  refresh: () => void;
};

const listWorkspace = (path: string) => bridge.listDir(path);

/**
 * A lazily read directory tree over Core's bounded listings (the inspector's Files pane and the IDE's
 * Explorer): the root, plus each directory the first time it is opened. A listing is kept until a
 * refresh; a failed read is not retried until then, so an unreadable directory cannot spin. A new
 * workspace starts from an empty tree. `list` must keep its identity (default: the project checkout).
 */
export function useDirTree(workspace: string, enabled: boolean, list: (path: string) => Promise<DirListing> = listWorkspace): DirTree {
  const [state, setState] = useState<TreeState>(empty);
  // A reply that started before a reset (a new workspace, a refresh) belongs to the old tree.
  const generation = useRef(0);

  const load = useCallback(async (path: string) => {
    const started = generation.current;
    setState((current) => ({ ...current, loading: { ...current.loading, [path]: true } }));
    try {
      const listing = await list(path);
      if (generation.current !== started) return;
      setState((current) => {
        const errors = { ...current.errors };
        delete errors[path];
        return { ...current, listings: { ...current.listings, [path]: listing }, errors, loading: { ...current.loading, [path]: false } };
      });
    } catch (error) {
      if (generation.current !== started) return;
      setState((current) => ({
        ...current,
        loading: { ...current.loading, [path]: false },
        errors: { ...current.errors, [path]: error instanceof Error ? error.message : String(error) },
      }));
    }
  }, [list]);

  useEffect(() => {
    generation.current += 1;
    setState(empty);
  }, [workspace]);

  useEffect(() => {
    if (!enabled) return;
    const expanded = state.expanded;
    // Folding a directory deliberately keeps its descendants' expansion choices. They are
    // not open branches from the root, though: after a refresh, read them only on reopening.
    const wanted = ["", ...Object.keys(expanded).filter((path) => {
      if (!path || !expanded[path]) return false;
      for (let slash = path.lastIndexOf("/"); slash > 0; slash = path.lastIndexOf("/", slash - 1)) {
        if (!expanded[path.slice(0, slash)]) return false;
      }
      return true;
    })];
    for (const path of wanted) {
      if (!state.listings[path] && !state.loading[path] && !state.errors[path]) void load(path);
    }
  }, [enabled, state.expanded, state.listings, state.loading, state.errors, load]);

  const toggle = useCallback((path: string) => {
    setState((current) => ({ ...current, expanded: { ...current.expanded, [path]: !current.expanded[path] } }));
  }, []);
  const setExpanded = useCallback((path: string, open: boolean) => {
    setState((current) => (Boolean(current.expanded[path]) === open ? current : { ...current, expanded: { ...current.expanded, [path]: open } }));
  }, []);
  const collapseAll = useCallback(() => {
    setState((current) => ({ ...current, expanded: {} }));
  }, []);
  const refresh = useCallback(() => {
    generation.current += 1;
    setState((current) => ({ ...current, listings: {}, loading: {}, errors: {} }));
  }, []);

  return { ...state, toggle, setExpanded, collapseAll, refresh };
}
