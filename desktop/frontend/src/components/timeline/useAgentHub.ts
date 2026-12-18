import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { HostEventsHistoryError } from "../../lib/host-events-history-error";
import type {
  HubCommandArgs,
  HubCommandOutcome,
  HubEventGap,
  HubEventNotice,
  HubTaskSpec,
  HubVerb,
  HubView,
  WorkerMessage,
} from "../../lib/hub-types";
import { stopOutcomeNotice } from "../../lib/execution-tasks";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { HostEvent } from "../../types";
import { isOutputEvent } from "./timeline-model";
import { useHubStream, type HubReadToken } from "./useHubStream";

const MAX_OUTPUT = 40;
const MAX_STEERS = 20;
const MAX_MESSAGES = 200;
const REFRESH_DELAY_MS = 150;
/** While the stream is live the view is still read every this many 3s ticks (30s). */
const LIVE_RECONCILE_TICKS = 10;
/** Bounded history reconciliation per live reconcile tick for silently dropped trailing notices (SR-02 B4). */
const HISTORY_RECONCILE_LIMIT = 200;
const MAX_HISTORY_RECONCILE_PAGES = 5;
/** Bounded pause before continuing remaining history pages when a reconcile tick hit the 5-page cap (R3-B4). */
const HISTORY_CONTINUE_DELAY_MS = 1000;
/** Bounded transient retry policy for events.history catch-up without resetting applied cursor (R3-SOL-04). */
export const MAX_HISTORY_TRANSIENT_RETRIES = 5;
const HISTORY_RETRY_BASE_MS = 2000;
const HISTORY_RETRY_MAX_MS = 30000;
/** Bounded durable-event dedup window for non-steer events per root session (R2-SOL-03 / R3-B2). */
const MAX_SEEN_DURABLE_EVENTS = 4096;
/** Dedicated bounded dedup table for unidentified agent.steer.applied events (R3-SOL-05). */
export const MAX_SEEN_STEER_EVENTS = 4096;
/**
 * After a failed read the poll waits before reading again, doubling up to the cap, instead of stopping
 * for good (HBS08-NEON-F06): a transient failure while the stream is down recovers on its own.
 */
const READ_RETRY_MS = 3000;
const READ_RETRY_MAX_MS = 30000;

/** When a poll that failed `failures` times in a row reads again. */
export function readRetryAt(now: number, failures: number): number {
  return now + Math.min(READ_RETRY_MS * 2 ** Math.max(0, failures - 1), READ_RETRY_MAX_MS);
}

/** When a transient events.history failure retries from its preserved applied cursor (R3-SOL-04). */
export function historyRetryAt(now: number, failures: number): number {
  return now + Math.min(HISTORY_RETRY_BASE_MS * 2 ** Math.max(0, failures - 1), HISTORY_RETRY_MAX_MS);
}

function durableEventKey(scope: string, event: HostEvent): string | null {
  if (event.reliability === "live") return null;
  const schema = event.schemaVersion ?? 1;
  const session = event.sessionId ?? "";
  if (event.id) return `${scope}\0${schema}\0${session}\0id:${event.id}`;
  if (event.cursor) return `${scope}\0${schema}\0${session}\0${event.type}\0c:${event.cursor}`;
  return null;
}

function isUnidentifiedSteerApplied(event: HostEvent): boolean {
  if (event.type !== "agent.steer.applied") return false;
  const commandId = typeof event.data?.commandId === "string" ? event.data.commandId : "";
  return !commandId;
}

function rememberDurableEvent(seen: Set<string>, key: string): boolean {
  if (seen.has(key) || seen.size >= MAX_SEEN_DURABLE_EVENTS) return false;
  seen.add(key);
  return true;
}

function isUnackedWorkerMessage(m: WorkerMessage): boolean {
  return Boolean(m.delivery) && m.delivery !== "acked" && !m.withdrawn;
}

function mergeWorkerMessages(existing: WorkerMessage[], incoming: WorkerMessage[]): WorkerMessage[] {
  if (incoming.length === 0) return existing;
  const byKey = new Map<string, WorkerMessage>();
  for (const m of existing) byKey.set(`${m.seq}:${m.id}`, m);
  let changed = false;
  for (const m of incoming) {
    const key = `${m.seq}:${m.id}`;
    const prev = byKey.get(key);
    if (
      !prev ||
      prev.delivery !== m.delivery ||
      prev.ackedAt !== m.ackedAt ||
      prev.receivedAt !== m.receivedAt ||
      prev.deliveredAt !== m.deliveredAt ||
      prev.attempts !== m.attempts ||
      prev.withdrawn !== m.withdrawn ||
      prev.body !== m.body
    ) {
      byKey.set(key, m);
      changed = true;
    }
  }
  if (!changed) return existing;
  return [...byKey.values()].sort((a, b) => a.seq - b.seq).slice(-MAX_MESSAGES);
}

/**
 * A steer this window sent. `unknown`: stream events that could carry its applied state were lost and
 * not replayed (HB-D02), so the page does not claim it is still queued.
 */
export type SteerRow = { commandId: string; sessionId: string; text: string; status: "queued" | "applied" | "unknown" };

// The event families whose live hints change what the view shows: a run's lifecycle and tools, the agent
// tree, its tasks, leases, jobs, debug sessions and kernels, and the commands and messages that act on
// them. Durable events have already passed the Go allowlist, unlike live hints.
const VIEW_EVENTS = ["agent.", "hub.command.", "run.", "session.", "tool.", "subagent.", "task.", "task_state.",
  "worker.", "job.", "debug.", "eval."];

function changesView(type: string): boolean {
  if (isOutputEvent(type)) return false;
  return VIEW_EVENTS.some(prefix => type.startsWith(prefix));
}

function refusalText(outcome: HubCommandOutcome, labels: AppCopy): string {
  switch (outcome.code) {
    case "stale_revision": return labels.hubCommandStale;
    case "run_inactive": return labels.hubCommandInactive;
    case "run_held": return labels.hubCommandHeld;
    case "worktree_owned": return labels.hubCommandWorktreeOwned;
    case "retry_in_thread": return labels.hubRetryInThreadHint;
    case "child_requires_parent": return labels.childRestartHint;
    case "invalid": return labels.hubCommandInvalid;
    case "duplicate": return labels.hubCommandDuplicate;
    default: return outcome.error || labels.hubCommandRejected;
  }
}

/**
 * The Agent Hub of one root session (module-2-agents DESIGN §14.7–§14.8): Core's HubView, the live
 * stream that keeps it current, and every action as a Hub command carrying the revision the view was
 * read at. Core owns the state; the hook keeps only the last projection it read, the events its stream
 * delivered and the steers this window sent. What the person types stays in the components.
 */
export function useAgentHub(rootSessionId: string, labels: AppCopy, workspace = "", workspaceGeneration = 0) {
  const [view, setView] = useState<HubView>();
  const [actionError, setActionError] = useState("");
  const [viewError, setViewError] = useState("");
  const [messagesError, setMessagesError] = useState("");
  const [historyError, setHistoryError] = useState("");
  const [streamError, setStreamError] = useState("");
  const error = actionError || viewError || messagesError || historyError || streamError;
  const [notice, setNotice] = useState("");
  // Core's answer to the last worker Stop, when it says something (HB-D06, HBS08-NEON-F03): a request is
  // not a stop, and a run elsewhere, a changed run, an unknown state or a truncated list each say so.
  const [stopNotice, setStopNotice] = useState<{ tone: "info" | "danger"; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [revision, setRevision] = useState(0);
  const [gap, setGap] = useState<HubEventGap>();
  const [resumed, setResumed] = useState(false);
  const [output, setOutput] = useState<HostEvent[]>([]);
  // The committed output window, so a replayed delivery is recognised without reading state.
  const outputRef = useRef<HostEvent[]>([]);
  const [steers, setSteers] = useState<SteerRow[]>([]);
  const [messages, setMessages] = useState<WorkerMessage[]>([]);
  // Stream-only events (steer states, output) were lost and not replayed: the panel says so (HB-D02).
  const [eventsLost, setEventsLost] = useState(false);

  const mounted = useRef(true);
  const rootRef = useRef(rootSessionId);
  rootRef.current = rootSessionId;
  const scopeKey = `${workspace}\0${workspaceGeneration}\0${rootSessionId}`;
  const scopeRef = useRef(scopeKey);
  scopeRef.current = scopeKey;
  // The steer of a command id, so an applied event (which carries no body) can name what it applied.
  const steerTexts = useRef(new Map<string, { text: string; sessionId: string }>());
  // SR-03: track per-session unidentified agent.steer.applied arrivals and stream loss epochs so a
  // steer whose ControlHub answer resolves AFTER an unidentified applied or reset enters as "unknown",
  // never falsely as "queued" (and without guessing identity from order, timing, or text).
  const pendingSteers = useRef(new Map<string, { sessionId: string; uncertain: boolean }>());
  const lostEpoch = useRef(0);
  // R2-SOL-03 / R3-B2: bounded durable event deduplication for general events, isolated from
  // unidentified agent.steer.applied so high-volume filler events never evict steer dedup entries.
  const seenDurableEvents = useRef(new Set<string>());
  // R3-SOL-05: dedicated bounded dedup table for unidentified agent.steer.applied. Never FIFO-evicts
  // recorded entries; if distinct unidentified steer events exceed MAX_SEEN_STEER_EVENTS, fails safe
  // (surfaces eventsLost and transitions steers to unknown rather than silently forgetting old keys).
  const seenUnidentifiedSteerApplied = useRef(new Set<string>());
  const steerDedupSaturated = useRef(false);
  // R3-B4 & R3-SOL-04: bounded history catch-up continuation and transient-error retry state.
  // Stored in refs so normal view refreshes do not lose preserved cursors or backoff deadlines.
  const historyPendingMore = useRef(false);
  // The next history page to read. A page that failed keeps its own cursor here (opaque, only ever
  // handed back) until that page completes, so a newer live cursor can never make the reader skip it
  // (R5-B3): view coverage and event progress advance separately.
  const historyPageCursor = useRef("");
  // Where this page chain last left the applied cursor. A completed page advances event progress only
  // while that position is still the applied one: a view read that covered more in the meantime wins.
  const historyChainApplied = useRef("");
  const historyContinueAtRef = useRef(0);
  const historyTransientFailures = useRef(0);
  const historyRetryAtRef = useRef(0);
  const historyRetryExhausted = useRef(false);
  const forceReconcileRef = useRef(false);
  const refreshTimer = useRef<number>();
  const refreshPending = useRef(false);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; window.clearTimeout(refreshTimer.current); };
  }, []);

  const scheduleRefresh = useCallback(() => {
    if (refreshPending.current) return;
    refreshPending.current = true;
    refreshTimer.current = window.setTimeout(() => {
      refreshPending.current = false;
      setRevision(value => value + 1);
    }, REFRESH_DELAY_MS);
  }, []);

  // Applies one notice and reports how many of its events it newly applied (R5-B3): the stream renews
  // its reconnect budget only on that count, never on the receipt of events it discarded as replays.
  const applyNotice = useCallback((next: HubEventNotice): number => {
    if (next.gap) {
      setGap(next.gap);
      setResumed(Boolean(next.repaired));
    }
    // The opening notice and an event the stream handled by re-reading both ask for Core's view.
    let refresh = Boolean(next.opened || next.refresh);
    let applied = 0;
    const activeScope = scopeRef.current;
    for (const event of next.events) {
      let credit = true;
      const key = durableEventKey(activeScope, event);
      if (key !== null) {
        if (isUnidentifiedSteerApplied(event)) {
          if (seenUnidentifiedSteerApplied.current.has(key)) {
            // R3-SOL-05: identical unidentified steer.applied already recorded in dedicated table.
            continue;
          }
          if (seenUnidentifiedSteerApplied.current.size < MAX_SEEN_STEER_EVENTS) {
            seenUnidentifiedSteerApplied.current.add(key);
          } else {
            // Bounded capacity reached for unidentified steer.applied: do NOT FIFO-evict existing keys.
            // Surface honest uncertainty (eventsLost) instead of silently forgetting earlier events.
            steerDedupSaturated.current = true;
            lostEpoch.current += 1;
            setEventsLost(true);
            setSteers(rows => rows.map(row => row.status === "queued" ? { ...row, status: "unknown" } : row));
            continue;
          }
        } else {
          if (seenDurableEvents.current.has(key)) continue;
          // Continue consuming supported events after saturation, but cannot prove a new identity.
          credit = rememberDurableEvent(seenDurableEvents.current, key);
        }
      }
      // Only independently consumed effects or an exact reviewed event that invalidates the view
      // demonstrate progress; output that was already displayed does not count.
      if (event.type === "agent.steer.queued" || event.type === "agent.steer.applied") {
        const commandId = typeof event.data?.commandId === "string" ? event.data.commandId : "";
        const status: SteerRow["status"] = event.type === "agent.steer.applied" ? "applied" : "queued";
        if (!commandId && status === "applied") {
          // Core 9ccc2007 keeps no commandId on a durable steer event (its journal projection drops the
          // field, HB-D03): a steer of this session was applied and the page cannot tell which. Its queued
          // rows stop claiming to wait; the correlation is a Core requirement (DT04-CR-16), never a guess
          // from order or timing.
          const session = event.sessionId ?? "";
          for (const pending of pendingSteers.current.values()) {
            if (pending.sessionId === session) pending.uncertain = true;
          }
          setSteers(rows => rows.map(row => row.status === "queued" && row.sessionId === session ? { ...row, status: "unknown" } : row));
        } else if (commandId) {
          const sent = steerTexts.current.get(commandId);
          setSteers(rows => {
            const known = rows.find(row => row.commandId === commandId);
            // Idempotent: a replayed event (a resync after a hole) changes nothing it already changed.
            if (known) return rows.map(row => row.commandId === commandId && status === "applied" ? { ...row, status } : row);
            return [...rows, { commandId, sessionId: sent?.sessionId ?? event.sessionId ?? "", text: sent?.text ?? "", status }].slice(-MAX_STEERS);
          });
        }
        refresh = true;
        if (credit && (commandId || status === "applied")) applied += 1;
        continue;
      }
      if (isOutputEvent(event.type)) {
        // Output rows are the page's own bounded window: an event already in it changes nothing, so a
        // replayed delivery is not new progress (the ref mirrors the rows the page commits).
        if (!outputRef.current.some(row => row.id === event.id)) {
          outputRef.current = [...outputRef.current, event].slice(-MAX_OUTPUT);
          setOutput(outputRef.current);
          if (credit && key !== null) applied += 1;
        }
        continue;
      }
      // The backend passes on a durable event only because this panel re-reads Core's view for it
      // (desktopKnowsEvent, exact reviewed types): including ones the panel has no handling of its own for.
      if (key !== null || changesView(event.type)) { refresh = true; if (credit && key !== null) applied += 1; }
    }
    if (refresh) scheduleRefresh();
    return applied;
  }, [scheduleRefresh]);

  // Live stream through the Host: applied events in history order, live output, and the gap it reports
  // when deliveries were lost. The backend already read the history a gap missed; the view only reports
  // that it happened.
  const stream = useHubStream(
    rootSessionId,
    labels.hubStreamOff,
    {
      onNotice: applyNotice,
      onMissed: scheduleRefresh,
      onLost: () => {
        lostEpoch.current += 1;
        setEventsLost(true);
        setSteers(rows => rows.map(row => row.status === "queued" ? { ...row, status: "unknown" } : row));
      },
      onEnd: scheduleRefresh,
      onConnected: () => setStreamError(""),
      onError: cause => setStreamError(`${labels.hubStreamUnavailable}: ${String(cause)}`),
    },
    labels.hubStreamDegraded,
    workspace,
    workspaceGeneration,
  );
  const { live: streamLive, beginRead, viewRead, getAppliedCursor, isCurrentRead, advanceReconciledCursor, handleHistoryReset } = stream;

  // SR-02 B3 & R3-B5: track committed worker-message cursor and rows per root session so a mid-pagination
  // failure never drops committed pages or jumps past unapplied data, and unacked messages refresh in place.
  const workerStateRef = useRef<{ root: string; cursor: number; messages: WorkerMessage[] }>({
    root: rootSessionId,
    cursor: 0,
    messages: [],
  });
  useEffect(() => {
    rootRef.current = rootSessionId;
    scopeRef.current = `${workspace}\0${workspaceGeneration}\0${rootSessionId}`;
    workerStateRef.current = { root: rootSessionId, cursor: 0, messages: [] };
    pendingSteers.current.clear();
    seenDurableEvents.current.clear();
    seenUnidentifiedSteerApplied.current.clear();
    steerDedupSaturated.current = false;
    historyPendingMore.current = false;
    historyContinueAtRef.current = 0;
    historyPageCursor.current = "";
    historyChainApplied.current = "";
    historyTransientFailures.current = 0;
    historyRetryAtRef.current = 0;
    historyRetryExhausted.current = false;
    forceReconcileRef.current = false;
    lostEpoch.current += 1;
    steerTexts.current.clear();
    setMessages([]);
    setSteers([]);
    outputRef.current = [];
    setOutput([]);
    setGap(undefined);
    setResumed(false);
    setEventsLost(false);
    setBusy(false);
    setView(undefined);
    setNotice("");
    setStopNotice(null);
    setActionError("");
    setViewError("");
    setMessagesError("");
    setHistoryError("");
    setStreamError("");
  }, [rootSessionId, workspace, workspaceGeneration]);

  useEffect(() => {
    let disposed = false;
    let reading = false;
    let failures = 0;
    let retryAt = 0;
    let continueTimer: number | undefined;
    const armContinue = () => {
      if (disposed || historyRetryExhausted.current || !historyPendingMore.current || continueTimer !== undefined) {
        return;
      }
      const targetAt = historyRetryAtRef.current > 0 ? historyRetryAtRef.current : historyContinueAtRef.current;
      const delay = targetAt > 0 ? Math.max(0, targetAt - Date.now()) : HISTORY_CONTINUE_DELAY_MS;
      continueTimer = window.setTimeout(() => {
        continueTimer = undefined;
        if (!disposed && historyPendingMore.current && !historyRetryExhausted.current) {
          void read(true);
        }
      }, delay);
    };
    const reconcileTrailingHistory = async (token: HubReadToken) => {
      if (typeof bridge.eventsHistory !== "function") return;
      if (historyRetryExhausted.current) return;
      if (historyRetryAtRef.current > Date.now()) {
        armContinue();
        return;
      }
      // A failed or in-flight page owns the checkpoint until the whole chain is consumed.
      let after = historyPageCursor.current || getAppliedCursor();
      if (!after) {
        historyPendingMore.current = false;
        historyContinueAtRef.current = 0;
        historyPageCursor.current = "";
        return;
      }
      historyPageCursor.current = after;
      historyPendingMore.current = true;
      const valid = () => !disposed && isCurrentRead(token);
      if (!historyChainApplied.current) historyChainApplied.current = after;
      try {
        for (let pageIndex = 0; pageIndex < MAX_HISTORY_RECONCILE_PAGES; pageIndex++) {
          const page = await bridge.eventsHistory(rootSessionId, after, HISTORY_RECONCILE_LIMIT);
          if (!valid()) return;
          // Any successful history page clears prior transient history error/backoff state.
          historyTransientFailures.current = 0;
          historyRetryAtRef.current = 0;
          historyRetryExhausted.current = false;
          setHistoryError("");
          if (page.reset) {
            historyPendingMore.current = false;
            historyContinueAtRef.current = 0;
            historyPageCursor.current = "";
            historyChainApplied.current = "";
            handleHistoryReset(token);
            return;
          }
          if (page.events.length > 0) {
            applyNotice({
              sessionId: rootSessionId,
              stream: 0,
              seq: 0,
              events: page.events,
              cursor: page.nextCursor,
              repaired: true,
            });
          }
          if (page.nextCursor) {
            if (page.hasMore && page.nextCursor === after) {
              historyPendingMore.current = false;
              historyContinueAtRef.current = 0;
              historyPageCursor.current = "";
              historyChainApplied.current = "";
              handleHistoryReset(token);
              return;
            }
            after = page.nextCursor;
            // The pinned cursor moves with the page chain even when event progress may not (a view read
            // covered more meanwhile): the next page continues from here either way.
            historyPageCursor.current = after;
            advanceReconciledCursor(token, page.nextCursor, historyChainApplied.current);
            historyChainApplied.current = after;
          }
          if (!page.hasMore) {
            historyPendingMore.current = false;
            historyContinueAtRef.current = 0;
            historyPageCursor.current = "";
            historyChainApplied.current = "";
            return;
          }
          if (!page.nextCursor) {
            historyPendingMore.current = false;
            historyContinueAtRef.current = 0;
            historyPageCursor.current = "";
            historyChainApplied.current = "";
            handleHistoryReset(token);
            return;
          }
        }
        // R3-B4: preserve page 5's valid nextCursor instead of resetting/reporting eventsLost, and
        // continue remaining pages on a bounded continuation timer even without new Live traffic.
        historyPendingMore.current = true;
        historyContinueAtRef.current = Date.now() + HISTORY_CONTINUE_DELAY_MS;
        armContinue();
      } catch (cause) {
        if (!valid()) return;
        if (cause instanceof HostEventsHistoryError && cause.retry === "never") {
          // R3-B3 / R3-SOL-04: fail closed on terminal contract refusals (unknown required event,
          // newer schema/cursor schema, permission/cursor reset) without retrying or skipping.
          historyPendingMore.current = false;
          historyContinueAtRef.current = 0;
          historyPageCursor.current = "";
          historyChainApplied.current = "";
          historyTransientFailures.current = 0;
          historyRetryAtRef.current = 0;
          historyRetryExhausted.current = false;
          setHistoryError("");
          setStreamError(`${labels.hubStreamUnavailable}: ${String(cause)}`);
          handleHistoryReset(token);
          return;
        }
        // R3-SOL-04: transient transport/service failure preserves the last applied cursor (never
        // resets or skips) and retries with bounded exponential backoff without requiring Live notices.
        const nextFailures = historyTransientFailures.current + 1;
        historyTransientFailures.current = nextFailures;
        setHistoryError(`${labels.hubStreamUnavailable}: ${String(cause)}`);
        if (nextFailures <= MAX_HISTORY_TRANSIENT_RETRIES) {
          historyPendingMore.current = true;
          historyContinueAtRef.current = 0;
          historyRetryAtRef.current = historyRetryAt(Date.now(), nextFailures);
          armContinue();
        } else {
          historyPendingMore.current = false;
          historyContinueAtRef.current = 0;
          historyRetryAtRef.current = 0;
          historyRetryExhausted.current = true;
        }
      }
    };
    const read = async (reconcileTrailing = false) => {
      if (reading || Date.now() < retryAt) return;
      reading = true;
      // What this read covers is fixed before it begins: only notices taken earlier are in Core's view.
      const token = beginRead();
      try {
        const next = await bridge.hubView(rootSessionId);
        if (!disposed && scopeRef.current === scopeKey) {
          failures = 0;
          retryAt = 0;
          setView(next);
          setViewError("");
          // HubView does not recover durable stream-only state. Once a catch-up is due, pin its
          // starting checkpoint before a newer view read can advance the stream's resume position.
          const after = getAppliedCursor();
          if (reconcileTrailing && after && !historyRetryExhausted.current && !historyPageCursor.current) {
            historyPageCursor.current = after;
          }
          viewRead(historyPageCursor.current ? undefined : token);
          if (reconcileTrailing && (streamLive || historyPendingMore.current)) {
            await reconcileTrailingHistory(token);
          }
        }
      } catch (cause) {
        failures += 1;
        retryAt = readRetryAt(Date.now(), failures);
        if (!disposed) setViewError(`${labels.runtimeUnavailable}: ${String(cause)}`);
      } finally {
        reading = false;
      }
    };
    const shouldReconcileNow = forceReconcileRef.current;
    forceReconcileRef.current = false;
    void read(shouldReconcileNow);
    if (historyPendingMore.current && !historyRetryExhausted.current) armContinue();
    // Events drive the refresh while the stream is up; without it the view polls. A live stream is still
    // reconciled now and then: a Wails delivery has no acknowledgement, and the last notice of a quiet
    // stream that never arrived leaves no later number to show the hole.
    let ticks = 0;
    const timer = window.setInterval(() => {
      ticks += 1;
      const reconcile = !historyRetryExhausted.current && (historyPendingMore.current || (streamLive && ticks % LIVE_RECONCILE_TICKS === 0));
      if (!streamLive || (reconcile && historyRetryAtRef.current <= Date.now())) void read(reconcile);
    }, 3000);
    return () => {
      disposed = true;
      window.clearInterval(timer);
      if (continueTimer !== undefined) window.clearTimeout(continueTimer);
    };
  }, [rootSessionId, scopeKey, revision, streamLive, beginRead, viewRead, getAppliedCursor, isCurrentRead, advanceReconciledCursor, handleHistoryReset, applyNotice, labels.runtimeUnavailable, labels.hubStreamUnavailable]);

  useEffect(() => {
    let disposed = false;
    let reading = false;
    let failures = 0;
    let retryAt = 0;
    const read = async () => {
      if (reading || Date.now() < retryAt) return;
      reading = true;
      try {
        if (workerStateRef.current.root !== rootSessionId) {
          workerStateRef.current = { root: rootSessionId, cursor: 0, messages: [] };
        }
        let committed = workerStateRef.current.messages;
        let committedCursor = workerStateRef.current.cursor;
        // R3-B5: Core updates WorkerMessage delivery ("queued" -> "delivered" -> "acked") in place
        // without changing seq. Re-query from oldest unacked seq - 1 while any retained message is
        // unacked, then resume incremental polling from committedCursor once all are acked.
        let oldestUnackedSeq = 0;
        for (const m of committed) {
          if (isUnackedWorkerMessage(m) && (oldestUnackedSeq === 0 || m.seq < oldestUnackedSeq)) {
            oldestUnackedSeq = m.seq;
          }
        }
        let nextCursor = oldestUnackedSeq > 0 ? Math.max(0, oldestUnackedSeq - 1) : committedCursor;
        for (;;) {
          const page = await bridge.workerMessages(rootSessionId, nextCursor);
          if (disposed || workerStateRef.current.root !== rootSessionId) return;
          if (page.hasMore && page.cursor <= nextCursor) {
            throw new Error(labels.runtimeUnavailable);
          }
          if (page.messages.length > 0) {
            committed = mergeWorkerMessages(committed, page.messages);
          }
          const pageCursor = page.cursor > nextCursor ? page.cursor : nextCursor;
          committedCursor = Math.max(committedCursor, pageCursor);
          // Commit each completed page atomically: messages and cursor advance together (SR-02 B3).
          workerStateRef.current = { root: rootSessionId, cursor: committedCursor, messages: committed };
          setMessages(committed);
          nextCursor = pageCursor;
          if (!page.hasMore) break;
        }
        failures = 0;
        retryAt = 0;
        if (!disposed) setMessagesError("");
      } catch (cause) {
        failures += 1;
        retryAt = readRetryAt(Date.now(), failures);
        if (!disposed) setMessagesError(`${labels.runtimeUnavailable}: ${String(cause)}`);
      } finally {
        reading = false;
      }
    };
    void read();
    const timer = window.setInterval(() => { void read(); }, 2000);
    return () => { disposed = true; window.clearInterval(timer); };
  }, [rootSessionId, workspace, workspaceGeneration, revision, labels.runtimeUnavailable]);

  const applyOutcome = useCallback((outcome: HubCommandOutcome) => {
    if (outcome.agent?.sessionId) {
      const agent = outcome.agent;
      setView(current => current && { ...current, agents: current.agents.map(row => row.sessionId === agent.sessionId ? agent : row) });
    }
    if (outcome.status === "rejected") {
      setNotice(refusalText(outcome, labels));
      // A stale command means the projection moved on: read it again so the next action carries the
      // live revision instead of asking the person to press refresh.
      if (outcome.code === "stale_revision") scheduleRefresh();
      return;
    }
    // Core ran the command (or is still running it) but has no recorded outcome to return: the view is
    // the record of what it did, so read it rather than let the person send the command again.
    if (outcome.code === "pending" || outcome.code === "unrecorded") {
      setNotice(outcome.code === "pending" ? labels.hubCommandPending : labels.hubCommandUnrecorded);
      scheduleRefresh();
      return;
    }
    setNotice(outcome.status === "duplicate" ? labels.hubCommandDuplicate : outcome.note ?? "");
  }, [labels, scheduleRefresh]);

  const command = useCallback(async (agentId: string, verb: HubVerb, args?: HubCommandArgs, commandId = crypto.randomUUID()): Promise<HubCommandOutcome | undefined> => {
    const agent = view?.agents.find(row => row.sessionId === agentId);
    if (!agent || busy) return undefined;
    const owner = scopeKey;
    const current = () => mounted.current && scopeRef.current === owner;
    setBusy(true);
    try {
      const outcome = await bridge.controlHub({ sessionId: agent.sessionId, runId: agent.runId, commandId, expectedRevision: agent.revision, verb, args });
      if (current()) {
        setActionError("");
        applyOutcome(outcome);
      }
      return current() ? outcome : undefined;
    } catch (cause) {
      if (current()) setActionError(String(cause));
      return undefined;
    } finally {
      if (current()) setBusy(false);
    }
  }, [view, busy, applyOutcome, scopeKey]);

  /** A steer; true when Core took it (queued, duplicate, or ran without a recorded outcome). */
  const steer = useCallback(async (agentId: string, text: string): Promise<boolean> => {
    const commandId = crypto.randomUUID();
    const requestScope = scopeKey;
    const lostBefore = lostEpoch.current;
    const pending = { sessionId: agentId, uncertain: false };
    if (pendingSteers.current.size >= MAX_STEERS) return false;
    pendingSteers.current.set(commandId, pending);
    steerTexts.current.set(commandId, { text, sessionId: agentId });
    const outcome = await command(agentId, "steer", { text }, commandId);
    pendingSteers.current.delete(commandId);
    steerTexts.current.delete(commandId);
    if (!outcome || outcome.status === "rejected") return false;
    if (mounted.current && scopeRef.current === requestScope) {
      const uncertain = steerDedupSaturated.current || pending.uncertain || lostEpoch.current > lostBefore;
      const initialStatus: SteerRow["status"] = uncertain ? "unknown" : "queued";
      setSteers(rows =>
        rows.some(row => row.commandId === commandId)
          ? rows
          : [...rows, { commandId, sessionId: agentId, text, status: initialStatus }].slice(-MAX_STEERS),
      );
    }
    return true;
  }, [command, scopeKey]);

  const handoff = useCallback(async (agentId: string, args: { target?: string; agent?: string; note?: string }): Promise<boolean> => {
    const outcome = await command(agentId, "handoff", args);
    if (!outcome || outcome.status === "rejected") return false;
    if (mounted.current) setNotice(fill(labels.hubHandoffDone, { target: outcome.target || args.target || agentId }));
    return true;
  }, [command, labels]);

  // An action outside the command plane (a worker message, a task DAG, a proposed task, a subtree
  // cancel) changes the projection without an outcome to apply: read the view again.
  const act = useCallback(async (operation: () => Promise<unknown>): Promise<boolean> => {
    if (busy) return false;
    const current = () => mounted.current && scopeRef.current === scopeKey;
    setBusy(true);
    try {
      await operation();
      if (!current()) return false;
      setActionError(""); setNotice(""); setStopNotice(null); scheduleRefresh();
      return true;
    } catch (cause) {
      if (current()) setActionError(String(cause));
      return false;
    } finally {
      if (current()) setBusy(false);
    }
  }, [busy, scheduleRefresh, scopeKey]);

  return {
    view, error, notice, stopNotice, busy, gap, resumed, output, steers, messages, eventsLost,
    streamLive, streamEnd: stream.end, streamExhausted: stream.exhausted,
    reconnectStream: stream.reconnect,
    refresh: () => {
      if (historyRetryExhausted.current || historyTransientFailures.current > 0 || historyPendingMore.current) {
        historyTransientFailures.current = 0;
        historyRetryAtRef.current = 0;
        historyRetryExhausted.current = false;
        historyPendingMore.current = true;
        historyContinueAtRef.current = 0;
        forceReconcileRef.current = true;
      }
      setRevision(value => value + 1);
    },
    command,
    steer,
    handoff,
    configure: (rows: HubTaskSpec[]) => act(() => bridge.configureHub(rootSessionId, rows)),
    startTask: (taskId: string) => act(() => bridge.startProposedTask(rootSessionId, taskId)),
    cancelWorker: async (sessionId: string) => {
      let answer: ReturnType<typeof stopOutcomeNotice> = null;
      const done = await act(async () => { answer = stopOutcomeNotice(labels, await bridge.cancelSubtree(sessionId)); });
      if (done && mounted.current) setStopNotice(answer);
      return done;
    },
    sendMessage: (recipient: string, messageId: string, body: string) => act(() => bridge.sendWorkerMessage(rootSessionId, recipient, messageId, body)),
  };
}

export type AgentHub = ReturnType<typeof useAgentHub>;
