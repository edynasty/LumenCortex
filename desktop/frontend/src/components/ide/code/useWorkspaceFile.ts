/*
 * One checkout file for the IDE's editor, read through Core (docs/desktop-2.0/module-3-ide/DESIGN.md
 * §2.5). It is read when the editor shows it, again whenever the checkout's status revision moves
 * (window focus, Stage, Commit) and when Core commits an edit to the same path. An answer with the
 * revision already shown changes nothing, so the editor keeps its cursor, scroll and selection.
 */
import { useEffect, useState } from "react";
import { onRuntimeEvent } from "../../../lib/bridge";
import { editEventOf } from "../../../lib/editing-types";
import type { FileReadProblem, WorkspaceFile } from "../../../types";
import type { CheckoutEndpoint } from "../checkout-endpoint";

export type FileState =
  | { status: "loading" }
  | { status: "ready"; file: WorkspaceFile }
  | { status: "problem"; problem: FileReadProblem; size?: number }
  | { status: "error"; message: string };

/**
 * The last answer per file, so a tab shown again paints at once while it is read again. Bounded; the
 * oldest entry goes first. Content is held only for files an editor showed.
 */
const CACHE_MAX = 24;
const cache = new Map<string, FileState>();
function remember(key: string, state: FileState) {
  cache.delete(key);
  cache.set(key, state);
  if (cache.size > CACHE_MAX) cache.delete(cache.keys().next().value as string);
}

/** Test seam: forget every remembered read. */
export function forgetFileReads(): void {
  cache.clear();
}

/** Keeps the shown state when the new answer is the same file at the same revision. */
function settle(previous: FileState, next: FileState): FileState {
  if (previous.status === "ready" && next.status === "ready" && previous.file.revision === next.file.revision && previous.file.path === next.file.path) return previous;
  if (previous.status === "problem" && next.status === "problem" && previous.problem === next.problem && previous.size === next.size) return previous;
  return next;
}

export function useWorkspaceFile(input: {
  workspace: string;
  endpoint: CheckoutEndpoint;
  path: string;
  /** The checkout's status revision: a new one reads the file again. */
  revision: number;
}): { state: FileState; reload: () => void } {
  const { workspace, endpoint, path, revision } = input;
  const key = `${workspace}\n${endpoint.key}\n${path}`;
  const [read, setRead] = useState<{ key: string; state: FileState }>(() => ({ key, state: cache.get(key) ?? { status: "loading" } }));
  const [nudge, setNudge] = useState(0);
  // Another file in this editor slot starts from its own remembered read, never the previous one's.
  const current = read.key === key ? read.state : cache.get(key) ?? { status: "loading" as const };

  useEffect(() => {
    let cancelled = false;
    endpoint.readFile(path)
      .then((answer): FileState => {
        if (answer.file) return { status: "ready", file: answer.file };
        if (answer.problem) return { status: "problem", problem: answer.problem, size: answer.size };
        return { status: "error", message: "empty answer" };
      })
      .catch((err): FileState => ({ status: "error", message: err instanceof Error ? err.message : String(err) }))
      .then((next) => {
        if (cancelled) return;
        setRead((previous) => {
          const settled = settle(previous.key === key ? previous.state : cache.get(key) ?? { status: "loading" }, next);
          // An error is not remembered: the next time the tab shows, it reads again from loading.
          if (settled.status !== "error") remember(key, settled);
          return previous.key === key && previous.state === settled ? previous : { key, state: settled };
        });
      });
    return () => {
      cancelled = true;
    };
  }, [key, path, endpoint, revision, nudge]);

  // Core committed an edit to this path (an agent's write_file, apply_patch, …): read it again. The
  // event names a checkout-relative path; a commit in another checkout costs one read that answers
  // the revision already shown.
  useEffect(() => onRuntimeEvent((event) => {
    const edit = editEventOf(event);
    if (edit?.kind === "edit.committed" && edit.path === path) setNudge((n) => n + 1);
  }), [path]);

  return { state: current, reload: () => setNudge((n) => n + 1) };
}
