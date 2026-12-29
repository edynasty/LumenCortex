import { useCallback, useEffect, useRef, useState } from "react";
import { bridge, onRuntimeEvent } from "../../lib/bridge";
import { checkoutGitEndpoint, sessionGitEndpoint, type DiffScope, type GitEndpoint } from "./git-endpoint";
import { ChangesLoader, LOADING, type Changes, type ChangesSource } from "./changes-loader";

export type CheckoutSource = ChangesSource & {
  git: GitEndpoint;
  /** The thread whose agent writes this checkout; without one any thread's may. */
  sessionId?: string;
};

/** A thread's own checkout: its worktree, or the project's working tree. */
export function sessionChangesSource(sessionId: string): CheckoutSource {
  return {
    key: sessionId,
    sessionId,
    git: sessionGitEndpoint(sessionId),
    readFile: (path) => bridge.sessionReadWorkspaceFile(sessionId, path),
  };
}

/** The open project's working tree. */
export function projectChangesSource(workspace: string): CheckoutSource {
  return { key: `project:${workspace}`, git: checkoutGitEndpoint(), readFile: (path) => bridge.readWorkspaceFile(path) };
}

// What was last read, so a panel opened again shows it at once and corrects it, not a skeleton.
const held = new Map<string, Changes>();
const MAX_HELD = 6;

function hold(key: string, state: Changes) {
  held.delete(key);
  held.set(key, state);
  if (held.size > MAX_HELD) held.delete(held.keys().next().value as string);
}

/** Events that may have written the checkout. */
const WRITES = new Set(["edit.committed", "tool.end", "worktree.applied"]);

/**
 * A checkout's changes in one scope. They are read again while an agent works in it, when a run starts or
 * ends, and when the window comes back to the front; the view keeps its place through each.
 */
export function useChanges(source: CheckoutSource, scope: DiffScope, running: boolean) {
  const key = `${source.key}\0${scope}`;
  const [shown, setShown] = useState<{ key: string; state: Changes }>(() => ({ key, state: held.get(key) ?? LOADING }));
  const loader = useRef<ChangesLoader>();

  useEffect(() => {
    if (!source.key) return;
    const made = new ChangesLoader(source, scope, (state) => {
      if (state.phase === "ready") hold(key, state);
      setShown({ key, state });
    }, held.get(key));
    loader.current = made;
    const nudge = () => made.nudge();
    const stop = onRuntimeEvent((event) => {
      if ((source.sessionId === undefined || event.sessionId === source.sessionId) && WRITES.has(event.type)) made.nudge();
    });
    window.addEventListener("focus", nudge);
    return () => {
      made.dispose();
      stop();
      window.removeEventListener("focus", nudge);
    };
  }, [key, source, scope]);

  // The first read, and one when a run starts or ends.
  useEffect(() => void loader.current?.refresh(), [key, source, scope, running]);

  return {
    changes: shown.key === key ? shown.state : held.get(key) ?? LOADING,
    refresh: useCallback(() => loader.current?.refresh() ?? Promise.resolve(), []),
    want: useCallback((path: string) => loader.current?.want(path), []),
    retry: useCallback((path: string) => loader.current?.retry(path), []),
    seen: useCallback((path: string) => loader.current?.seen(path), []),
  };
}
