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
 *
 * Every snapshot, read and focus belongs to the window's workspace owner (DT07-AUDIT-F01): the same
 * session ID can exist in two projects, and Go generations tell two openings of one project apart.
 * When the owner changes the store forgets everything, and a read that was on its way for the
 * previous owner is dropped when it lands. A consumer opening a session joins a read on its way; a
 * refresh because Core's answer changed after that read started (a run ended during it) is made once
 * more after it, never merged into the older answer.
 */
import { useCallback, useEffect, useLayoutEffect, useRef, useSyncExternalStore } from "react";
import { bridge } from "./bridge";
import type { ContextGraphView } from "./context-evidence-types";
import { isWorkspaceUntrusted } from "./region-error";

const MAX_SESSIONS = 8;

export type ContextGraphEntry = {
  graph?: ContextGraphView;
  error?: unknown;
  loading: boolean;
};

const EMPTY: ContextGraphEntry = { loading: false };
/** The current owner's snapshots and reads by session ID; an owner change clears all three. */
const entries = new Map<string, ContextGraphEntry>();
const inflight = new Map<string, Promise<void>>();
/** Slots whose answer changed while their read was on its way: one more read follows it. */
const again = new Set<string>();
const listeners = new Set<() => void>();

let owner: { workspace: string; generation: number; trusted?: boolean } = { workspace: "", generation: 0 };
/**
 * Advances with every owner change. A read remembers the epoch it was made in and writes nothing
 * once it differs, so A -> B -> A never revives what was read for the first A.
 */
let epoch = 0;

export type ContextFocus = { sessionId: string; nodeId: string; nonce: number };
let focus: ContextFocus | null = null;
let nonce = 0;

function emit() {
  for (const listener of listeners) listener();
}

function put(key: string, entry: ContextGraphEntry) {
  entries.delete(key);
  entries.set(key, entry);
  while (entries.size > MAX_SESSIONS) {
    const oldest = entries.keys().next().value as string;
    entries.delete(oldest);
  }
  emit();
}

/** One read of the session for the owner epoch `mine`, then the one asked for meanwhile, if any. */
function read(sessionId: string, mine: number): Promise<void> {
  put(sessionId, { ...(entries.get(sessionId) ?? EMPTY), loading: true });
  // A synchronous throw (a binding this build lacks) becomes the read's failure like any other.
  return Promise.resolve().then(() => bridge.contextGraph(sessionId)).then(
    (graph) => {
      if (mine === epoch) put(sessionId, { graph, loading: false });
    },
    (cause) => {
      if (mine !== epoch) return;
      // A refusal revokes the last good snapshot too, including the thread's shared whisper.
      const untrusted = isWorkspaceUntrusted(cause);
      if (!untrusted) console.warn("GetContextGraph failed", cause);
      put(sessionId, { ...(untrusted ? EMPTY : entries.get(sessionId)), error: cause ?? "error", loading: false });
    },
  ).then(() => {
    if (mine === epoch && again.delete(sessionId)) return read(sessionId, mine);
  });
}

/**
 * Reads the session's graph for the current owner; the last snapshot stays meanwhile. A read already
 * on its way is joined. `changed` says Core's answer may have changed after that read started: then
 * one more read follows it (however many ask meanwhile), and the promise settles after both.
 */
export function loadContextGraph(sessionId: string, changed = false): Promise<void> {
  if (!sessionId || owner.trusted === false) return Promise.resolve();
  const running = inflight.get(sessionId);
  if (running) {
    if (changed) again.add(sessionId);
    return running;
  }
  // A previous owner's read of the same session ID may still settle later: it only removes itself.
  const chain: Promise<void> = read(sessionId, epoch).finally(() => {
    if (inflight.get(sessionId) === chain) inflight.delete(sessionId);
  });
  inflight.set(sessionId, chain);
  return chain;
}

export function contextGraphEntry(sessionId: string): ContextGraphEntry {
  return entries.get(sessionId) ?? EMPTY;
}

/**
 * Makes `workspace` at `generation` the owner of every snapshot. A change forgets every snapshot,
 * pending follow-up and focus of the previous owner; its reads still on their way are dropped.
 */
export function setContextGraphOwner(workspace: string, generation = 0, trusted?: boolean) {
  if (owner.workspace === workspace && owner.generation === generation && owner.trusted === trusted) return;
  owner = { workspace, generation, trusted };
  epoch += 1;
  entries.clear();
  inflight.clear();
  again.clear();
  focus = null;
  emit();
}

/**
 * Publishes the window's workspace owner to the store. A layout effect: it runs before any consumer's
 * effect of the same commit can read, so a first read is never asked for the previous owner.
 */
export function useContextGraphOwner(workspace: string, generation: number | undefined, trusted?: boolean) {
  useLayoutEffect(() => setContextGraphOwner(workspace, generation, trusted), [workspace, generation, trusted]);
}

function currentEpoch() {
  return epoch;
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** Workspace opening/generation epoch for other session reads with the same owner boundary. */
export function useContextOwnerEpoch(): number {
  return useSyncExternalStore(subscribe, currentEpoch);
}

/**
 * The session's shared snapshot. `readIfMissing` reads once when there is none (and none is on its
 * way); the caller decides every later read.
 */
export function useContextGraph(sessionId: string, readIfMissing = true) {
  const entry = useSyncExternalStore(subscribe, () => contextGraphEntry(sessionId));
  const ownerEpoch = useContextOwnerEpoch();
  useEffect(() => {
    if (!sessionId || !readIfMissing) return;
    const known = entries.get(sessionId);
    if (!known?.graph && !known?.error && !inflight.has(sessionId)) void loadContextGraph(sessionId);
  }, [sessionId, readIfMissing, ownerEpoch]);
  const load = useCallback(() => {
    if (ownerEpoch === epoch) return loadContextGraph(sessionId);
    return Promise.resolve();
  }, [sessionId, ownerEpoch]);
  return { ...entry, load };
}

/**
 * Reads the session's graph again when a run of it ends: the run may have changed what Core projects,
 * so a read that started before the end is followed by one more (DT07-AUDIT-F01).
 */
export function useRefreshContextOnRunEnd(sessionId: string, running: boolean) {
  const was = useRef({ sessionId, running });
  useEffect(() => {
    const before = was.current;
    was.current = { sessionId, running };
    if (sessionId && before.sessionId === sessionId && before.running && !running) void loadContextGraph(sessionId, true);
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

/** Test seam: forget every snapshot and focus, with no owner. */
export function resetContextGraphStore() {
  owner = { workspace: "", generation: 0 };
  epoch += 1;
  entries.clear();
  inflight.clear();
  again.clear();
  focus = null;
  emit();
}
