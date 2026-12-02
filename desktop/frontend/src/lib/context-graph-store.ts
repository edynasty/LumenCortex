/*
 * One bounded read of Core's context graph per session, shared by the Inspector's Context page and the
 * thread's Cognitive Whisper chip (CP-F08, INN-01). Both read the same snapshot; a second consumer of a
 * session does not issue a second GetContextGraph, and an in-flight read is joined, not repeated. No
 * timer: a read happens when a consumer opens a session it has no snapshot of, when a run of that
 * session ends (the consumer passes the event), or on an explicit refresh. At most MAX_SESSIONS
 * snapshots are kept, least recently used dropped first.
 *
 * It also carries the "show me this item" request from the chip to the Inspector: a focus on one
 * attention node of one session, consumed once by the page that shows it.
 */
import { useCallback, useEffect, useRef, useSyncExternalStore } from "react";
import { bridge } from "./bridge";
import type { ContextGraphView } from "./context-evidence-types";

const MAX_SESSIONS = 8;

export type ContextGraphEntry = {
  graph?: ContextGraphView;
  error?: unknown;
  loading: boolean;
};

const EMPTY: ContextGraphEntry = { loading: false };
const entries = new Map<string, ContextGraphEntry>();
const inflight = new Map<string, Promise<void>>();
const listeners = new Set<() => void>();

export type ContextFocus = { sessionId: string; nodeId: string; nonce: number };
let focus: ContextFocus | null = null;
let nonce = 0;

function emit() {
  for (const listener of listeners) listener();
}

function put(sessionId: string, entry: ContextGraphEntry) {
  entries.delete(sessionId);
  entries.set(sessionId, entry);
  while (entries.size > MAX_SESSIONS) {
    const oldest = entries.keys().next().value as string;
    entries.delete(oldest);
  }
  emit();
}

/** Reads the session's graph unless a read of it is already on its way; the last snapshot stays meanwhile. */
export function loadContextGraph(sessionId: string): Promise<void> {
  if (!sessionId) return Promise.resolve();
  const running = inflight.get(sessionId);
  if (running) return running;
  const before = entries.get(sessionId) ?? EMPTY;
  put(sessionId, { ...before, loading: true });
  // A synchronous throw (a binding this build lacks) becomes the read's failure like any other.
  const read = Promise.resolve().then(() => bridge.contextGraph(sessionId)).then(
    (graph) => put(sessionId, { graph, loading: false }),
    (cause) => {
      console.warn("GetContextGraph failed", cause); // consumers show the class, never the raw text
      put(sessionId, { ...(entries.get(sessionId) ?? EMPTY), error: cause ?? "error", loading: false });
    },
  ).finally(() => inflight.delete(sessionId));
  inflight.set(sessionId, read);
  return read;
}

export function contextGraphEntry(sessionId: string): ContextGraphEntry {
  return entries.get(sessionId) ?? EMPTY;
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/**
 * The session's shared snapshot. `readIfMissing` reads once when there is none (and none is on its
 * way); the caller decides every later read.
 */
export function useContextGraph(sessionId: string, readIfMissing = true) {
  const entry = useSyncExternalStore(subscribe, () => contextGraphEntry(sessionId));
  useEffect(() => {
    if (!sessionId || !readIfMissing) return;
    const known = entries.get(sessionId);
    if (!known?.graph && !known?.error && !inflight.has(sessionId)) void loadContextGraph(sessionId);
  }, [sessionId, readIfMissing]);
  const load = useCallback(() => loadContextGraph(sessionId), [sessionId]);
  return { ...entry, load };
}

/** Reads the session's graph again when a run of it ends: the run may have changed what Core projects. */
export function useRefreshContextOnRunEnd(sessionId: string, running: boolean) {
  const was = useRef({ sessionId, running });
  useEffect(() => {
    const before = was.current;
    was.current = { sessionId, running };
    if (sessionId && before.sessionId === sessionId && before.running && !running) void loadContextGraph(sessionId);
  }, [sessionId, running]);
}

/** Asks the Context page to bring one attention item of the session into view. */
export function focusContextNode(sessionId: string, nodeId: string) {
  nonce += 1;
  focus = { sessionId, nodeId, nonce };
  emit();
}

export function useContextFocus(): ContextFocus | null {
  return useSyncExternalStore(subscribe, () => focus);
}

/** The page has shown the focus; a later visit to the page does not show it again. */
export function clearContextFocus(handled: number) {
  if (focus?.nonce !== handled) return;
  focus = null;
  emit();
}

/** Test seam: forget every snapshot and focus. */
export function resetContextGraphStore() {
  entries.clear();
  inflight.clear();
  focus = null;
  emit();
}
