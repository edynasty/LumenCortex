import { useCallback, useEffect, useRef, useState } from "react";
import { bridge, onHubEvent } from "../../lib/bridge";
import type { HubEventNotice } from "../../lib/hub-types";

/** A stream that ended without proven progress is restarted after this delay, doubled each time. */
const RECONNECT_DELAY_MS = 1000;
const RECONNECT_MAX_DELAY_MS = 30000;
/**
 * Sustained uptime (without closing or resetting) required before an idle opened stream counts as
 * proven recovery and resets the automatic reconnect budget (R3-SOL-01).
 */
const HEALTHY_STREAM_MS = 30000;
/**
 * Maximum consecutive failed subscribes, no-progress closes, or consecutive resyncs before
 * automatic reconnect stops and the panel enters explicit degraded-polling mode (R2-SOL-02, R3-SOL-01).
 * Only proven useful progress (applied events without resync loop, or sustained uptime) resets the
 * counter; manual `reconnect()` starts a fresh recovery cycle.
 */
export const MAX_AUTO_RECONNECT_ATTEMPTS = 5;
/** Notices held while the stream that sends them is not yet known; past it they count as missed. */
const MAX_HELD_NOTICES = 256;
/**
 * Mounts of this hook that have held the window's one Hub stream, in order (R5-B3). An unmount stops the
 * stream only while it is still the newest mount: a stop issued by a mount that a later one replaced can
 * never kill the newer stream, which would leave the panel believing it is live over nothing.
 */
let hubMounts = 0;
/** Resyncs after a hole within this window; past it the events of a hole are reported lost instead. */
const MAX_RESYNCS = 3;
const RESYNC_WINDOW_MS = 60000;
/**
 * Events whose first delivery in one owner a legacy (void-returning) `onNotice` may still have applied.
 * The record is bounded (R5-B3): past it the stream stops crediting deliveries and relies on sustained
 * uptime, so a replay flood degrades to explicit polling instead of renewing the budget for ever.
 */
const MAX_REMEMBERED_DELIVERIES = 4096;

type Handlers = {
  /**
   * A delivery of the live stream: its events, any gap, and whether the view must be re-read.
   *
   * Returns how many events it newly applied (`true` for at least one). A callback that returns
   * nothing cannot report application; the stream then credits only the first delivery of each event
   * in this owner (bounded by MAX_REMEMBERED_DELIVERIES) and stops crediting once that record is full.
   * Only a credited application (or sustained healthy uptime) replenishes the reconnect budget.
   */
  onNotice: (next: HubEventNotice) => void | number | boolean;
  /** A notice was not received, or could not be applied: the panel re-reads Core's view. */
  onMissed: () => void;
  /**
   * Events the panel keeps only from the stream (a steer's applied state, live output) were not received
   * and will not be replayed: what the panel shows of them may be incomplete (HB-D02).
   */
  onLost: () => void;
  /** The stream ended without the panel stopping it; the panel reads its view instead. */
  onEnd: () => void;
  /** The stream connected (StartHubEvents returned a positive stream number). */
  onConnected?: () => void;
  /** The stream could not be started. */
  onError: (cause: unknown) => void;
};

/**
 * What one read covers (R5-B3). `owner` and `epoch` are the stream token: a read begun under another
 * owner, or before a reset/owner change bumped the epoch, covers none of the positions that were
 * dropped. `cursor` is event progress: the newest cursor taken before the read began, kept as an opaque
 * token that is only ever handed back, never ordered. `appliedAt` is a counter of promotions: it lets a
 * read tell that the applied position moved since it began, which is a comparison of counters and never
 * an ordering of cursors. A view read promotes this cursor; a history page promotes its own next cursor
 * only while it still continues from where this page chain last left the applied position.
 */
export type HubReadToken = { session: string; owner: string; epoch: number; cursor: string; appliedAt: number };

/**
 * The window's Hub event stream for one session, through the Host.
 *
 * Cursors (DT04 §12.1). A notice's `cursor` is the backend's processed position, not proof that this page
 * applied anything. The page keeps two positions of its own: the newest cursor of a notice it took
 * (`taken`), and the applied cursor, which is a taken cursor promoted only when a read of Core's view
 * that began after that notice arrived succeeded. Only the applied cursor is resumed; a failed read
 * promotes nothing.
 *
 * Holes (HB-D02). Core's view is not the panel's whole state: a steer's applied state and the output
 * window exist only as events. So a notice that never arrived, or that the page could not apply, is not
 * covered by a later view read, and nothing after it is taken. The stream is replaced by one resuming
 * after the applied cursor, whose history replays every durable event from there (the panel applies a
 * replayed event idempotently). Resyncs are bounded (MAX_RESYNCS per RESYNC_WINDOW_MS): past the bound,
 * and whenever the stream ends with a reset, the events in between are reported lost (`onLost`) rather
 * than silently treated as caught up, and the stream carries on.
 *
 * Bounded reconnect (R2-SOL-02 / R3-SOL-01). A single owner drives `bridge.startHubEvents` directly with
 * exponential backoff up to `MAX_AUTO_RECONNECT_ATTEMPTS`. `Opened` alone (or duplicate `Opened`) never
 * resets the retry budget, and repeated `Resync` closures are bounded independently so an Opened->Resync
 * loop enters `exhausted = true` deterministically while preserving view state and the last applied cursor.
 * A workspace or generation change always starts with a fresh budget.
 */
export function useHubStream(
  sessionId: string,
  fallbackEnd: string,
  handlers: Handlers,
  degradedEnd?: string,
  workspace = "",
  workspaceGeneration = 0,
) {
  const [live, setLive] = useState(false);
  // Why the last stream ended, while the panel polls instead.
  const [end, setEnd] = useState("");
  // True once automatic subscribe retries exhausted their finite budget; user can still call `reconnect()`.
  const [exhausted, setExhausted] = useState(false);
  const started = useRef(false);
  const applied = useRef("");
  const taken = useRef("");
  // How many times this owner has promoted a position (view coverage or a completed history page). A
  // read token records it, so a promotion is refused when the applied position moved since the read
  // began: counters, never an ordering of the opaque cursors themselves.
  const appliedSeq = useRef(0);
  // Bumped when the page's positions are dropped (a reset, another session or workspace generation):
  // a read begun before cannot promote a cursor of the positions it dropped.
  const epoch = useRef(0);
  // Per-stream progress tracking (R3-SOL-01): distinguish first Opened, duplicate Opened,
  // actual event progress, and sustained healthy uptime.
  const openedSeen = useRef(false);
  const openedAt = useRef(0);
  // Proven application in the running stream: a credited `onNotice` result, never mere receipt.
  const hadUsefulEvent = useRef(false);
  const failures = useRef(0);
  const consecutiveResyncs = useRef(0);
  const exhaustedRef = useRef(false);
  const reconnectAt = useRef<{ at: number }>();
  // Single-owner subscription guard: at most one startHubEvents call in flight per owner.
  const disposedRef = useRef(false);
  const ownerRef = useRef({ sessionId, workspace, workspaceGeneration });
  ownerRef.current = { sessionId, workspace, workspaceGeneration };
  const ownerKey = `${workspace}\0${workspaceGeneration}\0${sessionId}`;
  const ownerKeyRef = useRef(ownerKey);
  ownerKeyRef.current = ownerKey;
  // Legacy callbacks (no application count) are credited once per event id in this owner, bounded:
  // past MAX_REMEMBERED_DELIVERIES no further delivery is credited, so a replay flood cannot renew
  // the budget for ever. A remount starts a fresh record together with the panel's fresh state.
  const delivered = useRef(new Set<string>());
  const deliveriesSaturated = useRef(false);
  const connectSeq = useRef(0);
  const connecting = useRef(false);
  // The stream this panel runs (undefined while its start has not answered), the newest stream number
  // it has started, the notices held until the start answers, and the last notice number taken.
  const stream = useRef<number>();
  const floor = useRef(0);
  const held = useRef<HubEventNotice[]>([]);
  const heldOverflow = useRef(false);
  const lastSeq = useRef(0);
  // The running stream had a hole: nothing more of it is taken; it is being replaced (resync).
  const broken = useRef(false);
  const resyncs = useRef<number[]>([]);
  const current = useRef({ handlers, fallbackEnd, degradedEnd });
  current.current = { handlers, fallbackEnd, degradedEnd };

  const takeRef = useRef<(next: HubEventNotice) => void>(() => {});
  const holeRef = useRef<() => boolean>(() => false);

  const connect = useCallback((after: string) => {
    if (disposedRef.current) return;
    epoch.current += 1;
    taken.current = after;
    const seq = ++connectSeq.current;
    const target = { ...ownerRef.current };
    connecting.current = true;
    reconnectAt.current = undefined;
    openedSeen.current = false;
    openedAt.current = 0;
    hadUsefulEvent.current = false;
    stream.current = undefined;
    held.current = [];
    heldOverflow.current = false;
    lastSeq.current = 0;
    broken.current = false;
    bridge.startHubEvents(target.sessionId, after)
      .then(id => {
        if (
          disposedRef.current ||
          connectSeq.current !== seq ||
          ownerRef.current.sessionId !== target.sessionId ||
          ownerRef.current.workspace !== target.workspace ||
          ownerRef.current.workspaceGeneration !== target.workspaceGeneration
        ) {
          return;
        }
        connecting.current = false;
        if (!id) {
          // No stream was started (a host without one): the panel polls.
          held.current = [];
          heldOverflow.current = false;
          setLive(false);
          return;
        }
        reconnectAt.current = undefined;
        exhaustedRef.current = false;
        setExhausted(false);
        floor.current = Math.max(floor.current, id - 1);
        stream.current = id;
        const mine = held.current.filter(next => next.stream === id);
        const overflow = heldOverflow.current;
        held.current = [];
        heldOverflow.current = false;
        setLive(true);
        setEnd("");
        current.current.handlers.onConnected?.();
        for (const next of mine) {
          if (stream.current !== id) break;
          takeRef.current(next);
        }
        // Held notices were dropped: a hole in this stream.
        if (overflow && stream.current === id && !broken.current) holeRef.current();
      })
      .catch(cause => {
        if (
          disposedRef.current ||
          connectSeq.current !== seq ||
          ownerRef.current.sessionId !== target.sessionId ||
          ownerRef.current.workspace !== target.workspace ||
          ownerRef.current.workspaceGeneration !== target.workspaceGeneration
        ) {
          return;
        }
        connecting.current = false;
        held.current = [];
        heldOverflow.current = false;
        stream.current = undefined;
        broken.current = false;
        setLive(false);
        failures.current += 1;
        const budgetUsed = failures.current + consecutiveResyncs.current;
        if (budgetUsed >= MAX_AUTO_RECONNECT_ATTEMPTS) {
          exhaustedRef.current = true;
          setExhausted(true);
          reconnectAt.current = undefined;
          setEnd(current.current.degradedEnd || current.current.fallbackEnd);
        } else {
          const delay = Math.min(RECONNECT_MAX_DELAY_MS, RECONNECT_DELAY_MS * 2 ** (budgetUsed - 1));
          reconnectAt.current = { at: Date.now() + delay };
        }
        current.current.handlers.onError(cause);
      });
  }, []);

  // A notice of the running stream was not received or not applied. A later view read does not cover
  // the events only the stream carries, so the stream is replaced by one replaying history after the
  // applied cursor (or, before any read promoted one, after the last notice taken without a hole). With
  // no such cursor, or past the resync bound, the events are reported lost and the stream carries on.
  const hole = useCallback(() => {
    const { handlers } = current.current;
    handlers.onMissed();
    const now = Date.now();
    resyncs.current = resyncs.current.filter(at => now - at < RESYNC_WINDOW_MS);
    const after = applied.current || taken.current;
    if (!after || resyncs.current.length >= MAX_RESYNCS || consecutiveResyncs.current + failures.current >= MAX_AUTO_RECONNECT_ATTEMPTS) {
      handlers.onLost();
      return false;
    }
    consecutiveResyncs.current += 1;
    resyncs.current.push(now);
    broken.current = true;
    taken.current = after;
    stream.current = undefined;
    connect(after);
    return true;
  }, [connect]);
  holeRef.current = hole;

  // Credits the first delivery of each event to a legacy callback that cannot report application.
  // Bounded: once the record is full nothing more is credited (conservative), and a remount starts a
  // fresh record because the consumer's own dedup starts fresh too.
  const countNewDeliveries = useCallback((events: HubEventNotice["events"]) => {
    let count = 0;
    for (const event of events) {
      const key = event.id || (event.cursor ? `${event.type}\0${event.cursor}` : "");
      if (!key) {
        count += 1;
        continue;
      }
      if (deliveriesSaturated.current || delivered.current.has(key)) continue;
      if (delivered.current.size >= MAX_REMEMBERED_DELIVERIES) {
        deliveriesSaturated.current = true;
        continue;
      }
      delivered.current.add(key);
      count += 1;
    }
    return count;
  }, []);

  const take = useCallback((next: HubEventNotice) => {
    const { handlers } = current.current;
    if (broken.current) return;
    const missing = next.seq !== lastSeq.current + 1;
    if (next.seq <= lastSeq.current) return;
    lastSeq.current = next.seq;
    if (next.closed) {
      if (missing) handlers.onMissed();
      const sustainedHealth = !missing && openedAt.current > 0 && Date.now() - openedAt.current >= HEALTHY_STREAM_MS;
      const provenProgress = !missing && (hadUsefulEvent.current || sustainedHealth);
      const received = next.events.length > 0;
      if (next.reset) {
        // R3-SOL-01: Resync/reset closures NEVER unconditionally reset the retry budget; even when
        // Opened (or events) preceded an immediate resync, consecutive resyncs exhaust a finite budget.
        consecutiveResyncs.current += 1;
        const budgetUsed = failures.current + consecutiveResyncs.current;
        if (budgetUsed >= MAX_AUTO_RECONNECT_ATTEMPTS) {
          exhaustedRef.current = true;
          setExhausted(true);
          reconnectAt.current = undefined;
          setEnd(next.error || current.current.degradedEnd || current.current.fallbackEnd);
        } else {
          // Receipt alone does not renew the budget, but a stream that was delivering retries at once.
          const delay =
            (provenProgress || received) && consecutiveResyncs.current === 1
              ? 0
              : Math.min(RECONNECT_MAX_DELAY_MS, RECONNECT_DELAY_MS * 2 ** (budgetUsed - 1));
          reconnectAt.current = { at: Date.now() + delay };
          setEnd(next.error || current.current.fallbackEnd);
        }
      } else if (provenProgress) {
        failures.current = 0;
        consecutiveResyncs.current = 0;
        reconnectAt.current = { at: Date.now() };
        setEnd(next.error || current.current.fallbackEnd);
      } else {
        // Closed without proven application or sustained health: consume budget (Opened and receipt
        // alone do NOT reset).
        failures.current += 1;
        const budgetUsed = failures.current + consecutiveResyncs.current;
        if (budgetUsed >= MAX_AUTO_RECONNECT_ATTEMPTS) {
          exhaustedRef.current = true;
          setExhausted(true);
          reconnectAt.current = undefined;
          setEnd(next.error || current.current.degradedEnd || current.current.fallbackEnd);
        } else {
          // First unexpected close of an opened stream reconnects immediately while still consuming 1 attempt.
          const delay =
            openedSeen.current && budgetUsed === 1
              ? 0
              : Math.min(RECONNECT_MAX_DELAY_MS, RECONNECT_DELAY_MS * 2 ** (budgetUsed - 1));
          reconnectAt.current = { at: Date.now() + delay };
          setEnd(next.error || current.current.fallbackEnd);
        }
      }
      // The closing cursor is the backend's processed position: it is never adopted. A reset also drops
      // the page's own positions, so the next stream starts at the end and what happened in between is
      // not replayed.
      if (next.reset) {
        applied.current = "";
        taken.current = "";
        appliedSeq.current += 1;
        epoch.current += 1;
        handlers.onLost();
      }
      stream.current = undefined;
      setLive(false);
      epoch.current += 1;
      taken.current = applied.current;
      handlers.onEnd();
      return;
    }
    if (missing && hole()) return;
    if (next.opened && !openedSeen.current) {
      // First Opened marks stream handshake open, NOT proven recovery (R3-SOL-01).
      openedSeen.current = true;
      openedAt.current = Date.now();
    }
    let appliedNow = 0;
    try {
      const outcome = handlers.onNotice(next);
      if (typeof outcome === "number") appliedNow = outcome;
      else if (outcome === true) appliedNow = 1;
      else appliedNow = countNewDeliveries(next.events);
    } catch {
      // Not applied: its cursor is not taken, and neither is any later one of this stream.
      hole();
      return;
    }
    if (appliedNow > 0) {
      // Proven new application: replenish the subscribe failure budget; reset the consecutive resync
      // budget only after sustained healthy uptime without resetting (R3-SOL-01, R5-B3).
      hadUsefulEvent.current = true;
      failures.current = 0;
      if (openedAt.current > 0 && Date.now() - openedAt.current >= HEALTHY_STREAM_MS) {
        consecutiveResyncs.current = 0;
      }
      if (exhaustedRef.current) {
        exhaustedRef.current = false;
        setExhausted(false);
      }
    }
    // Event progress (the cursor this notice covers) is taken even when the consumer discarded every
    // event as already applied: a later view read may cover it, but it never proves new application.
    if (next.cursor) taken.current = next.cursor;
  }, [hole, countNewDeliveries]);
  takeRef.current = take;

  // The listener lives as long as the panel's (session, workspace, generation) owner and stops the
  // window's stream when it changes. A new workspace generation never inherits an exhausted budget.
  useEffect(() => {
    const mount = ++hubMounts;
    disposedRef.current = false;
    ownerRef.current = { sessionId, workspace, workspaceGeneration };
    connectSeq.current += 1;
    connecting.current = false;
    started.current = false;
    applied.current = "";
    taken.current = "";
    appliedSeq.current += 1;
    epoch.current += 1;
    openedSeen.current = false;
    openedAt.current = 0;
    hadUsefulEvent.current = false;
    failures.current = 0;
    consecutiveResyncs.current = 0;
    exhaustedRef.current = false;
    reconnectAt.current = undefined;
    stream.current = undefined;
    held.current = [];
    heldOverflow.current = false;
    lastSeq.current = 0;
    broken.current = false;
    resyncs.current = [];
    delivered.current.clear();
    deliveriesSaturated.current = false;
    setLive(false);
    setEnd("");
    setExhausted(false);
    const off = onHubEvent(next => {
      if (disposedRef.current || ownerKeyRef.current !== ownerKey || next.sessionId !== sessionId || next.stream <= floor.current) return;
      if (stream.current === undefined) {
        if (held.current.length < MAX_HELD_NOTICES) held.current.push(next);
        else heldOverflow.current = true;
        return;
      }
      if (next.stream === stream.current) take(next);
    });
    return () => {
      disposedRef.current = true;
      connectSeq.current += 1;
      connecting.current = false;
      off();
      // A later mount owns the stream now: its start already replaced this one, and stopping here would
      // end the stream the page is showing.
      if (hubMounts !== mount) return;
      void bridge.stopHubEvents().catch(() => undefined);
    };
  }, [sessionId, workspace, workspaceGeneration, take]);

  /** Called as a read of Core's view begins: the token names what a successful read will cover. */
  const beginRead = useCallback((): HubReadToken => ({
    session: sessionId,
    owner: ownerKeyRef.current,
    epoch: epoch.current,
    cursor: taken.current,
    appliedAt: appliedSeq.current,
  }), [sessionId]);

  /**
   * The panel read its view. A token from `beginRead` promotes what that read covered to the applied
   * cursor, but only when it belongs to this owner and this stream epoch: a read begun before a reset,
   * an owner change or a stream replacement covers none of the positions that replaced it. The first
   * read starts the stream; a later one restarts an ended stream once its delay has passed, unless
   * automatic reconnect has exhausted its finite retry budget.
   */
  const viewRead = useCallback((token?: HubReadToken) => {
    if (
      token &&
      token.owner === ownerKeyRef.current &&
      token.epoch === epoch.current &&
      token.appliedAt === appliedSeq.current &&
      token.cursor
    ) {
      applied.current = token.cursor;
      appliedSeq.current += 1;
      token.appliedAt = appliedSeq.current;
    }
    if (exhaustedRef.current || connecting.current) return;
    const pending = reconnectAt.current;
    if (!started.current) {
      started.current = true;
      connect(applied.current);
    } else if (pending && Date.now() >= pending.at) {
      reconnectAt.current = undefined;
      connect(applied.current);
    }
  }, [connect]);

  /** Explicit user recovery from degraded polling: resets retry budget and reconnects from applied cursor. */
  const manualReconnect = useCallback(() => {
    if (disposedRef.current || connecting.current) return;
    failures.current = 0;
    consecutiveResyncs.current = 0;
    exhaustedRef.current = false;
    setExhausted(false);
    setEnd("");
    reconnectAt.current = undefined;
    started.current = true;
    connect(applied.current);
  }, [connect]);

  const getAppliedCursor = useCallback(() => applied.current, []);
  const isCurrentRead = useCallback((token: HubReadToken) => (
    !disposedRef.current && token.owner === ownerKeyRef.current && token.epoch === epoch.current
  ), []);

  // A completed history page covers event progress up to its next cursor, but only for the owner and
  // epoch the read began under, only while the applied position has not moved since the read began
  // (appliedAt), and only while the page still continues from where this chain last left it (from).
  // Cursors stay opaque: this assigns one and compares identities, it never orders them.
  const advanceReconciledCursor = useCallback((token: HubReadToken, nextCursor: string, from: string) => {
    if (!nextCursor || token.owner !== ownerKeyRef.current || token.epoch !== epoch.current || broken.current) return;
    if (token.appliedAt !== appliedSeq.current || applied.current !== from) return;
    taken.current = nextCursor;
    applied.current = nextCursor;
    appliedSeq.current += 1;
    token.appliedAt = appliedSeq.current;
  }, []);

  const handleHistoryReset = useCallback((token: HubReadToken) => {
    if (token.owner !== ownerKeyRef.current || token.epoch !== epoch.current) return;
    applied.current = "";
    taken.current = "";
    appliedSeq.current += 1;
    epoch.current += 1;
    current.current.handlers.onLost();
  }, []);

  return {
    live,
    end,
    exhausted,
    reconnect: manualReconnect,
    beginRead,
    viewRead,
    getAppliedCursor,
    isCurrentRead,
    advanceReconciledCursor,
    handleHistoryReset,
  };
}
