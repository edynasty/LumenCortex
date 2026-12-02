import { useCallback, useEffect, useRef, useState } from "react";
import { bridge, onHubEvent } from "../../lib/bridge";
import type { HubEventNotice } from "../../lib/hub-types";

/** A stream that ended without delivering anything is restarted after this delay, doubled each time. */
const RECONNECT_DELAY_MS = 1000;
const RECONNECT_MAX_DELAY_MS = 30000;
/** Notices held while the stream that sends them is not yet known; past it they count as missed. */
const MAX_HELD_NOTICES = 256;
/** Resyncs after a hole within this window; past it the events of a hole are reported lost instead. */
const MAX_RESYNCS = 3;
const RESYNC_WINDOW_MS = 60000;

type Handlers = {
  /** A delivery of the live stream: its events, any gap, and whether the view must be re-read. */
  onNotice: (next: HubEventNotice) => void;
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

/** What a read of Core's view covers: the cursor of the newest notice taken before the read began. */
export type HubReadToken = { session: string; epoch: number; cursor: string };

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
 * Streams. Every start returns the stream's number and every notice carries it: notices of a stream
 * this panel replaced (or of a previous mount) are ignored, and notices that arrive before the start
 * answers are held until it does. A stream numbers its notices from 1; a hole means a notice never
 * arrived.
 *
 * The first view read starts the stream at the end of the history (`viewRead`); its opening notice makes
 * the panel read the view once more, so nothing between the two is missed. A stream that ended for a
 * resync or a refused cursor is not resumed from any cursor: the panel re-reads Core's view and the next
 * stream starts at the end. A stream that ended without opening is restarted only after a delay that
 * doubles each time, so a stream the Host keeps refusing cannot become a reconnect loop. Restarts happen
 * on a view read, which the panel's poll keeps doing while the stream is down.
 */
export function useHubStream(sessionId: string, fallbackEnd: string, handlers: Handlers) {
  const [live, setLive] = useState(false);
  // Why the last stream ended, while the panel polls instead.
  const [end, setEnd] = useState("");
  // The stream to run: the cursor it resumes after. A new value replaces the window's stream.
  const [connection, setConnection] = useState<{ after: string; attempt: number }>();
  const started = useRef(false);
  const applied = useRef("");
  const taken = useRef("");
  // Bumped when the page's positions are dropped (a reset, another session): a read begun before cannot
  // promote a cursor of the positions it dropped.
  const epoch = useRef(0);
  const delivered = useRef(false);
  const failures = useRef(0);
  const reconnect = useRef<{ at: number }>();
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
  const current = useRef({ handlers, fallbackEnd });
  current.current = { handlers, fallbackEnd };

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
    if (!after || resyncs.current.length >= MAX_RESYNCS) {
      handlers.onLost();
      return false;
    }
    resyncs.current.push(now);
    broken.current = true;
    taken.current = after;
    stream.current = undefined;
    setConnection(previous => ({ after, attempt: (previous?.attempt ?? 0) + 1 }));
    return true;
  }, []);

  const take = useCallback((next: HubEventNotice) => {
    const { handlers } = current.current;
    if (broken.current) return;
    const missing = next.seq !== lastSeq.current + 1;
    lastSeq.current = Math.max(lastSeq.current, next.seq);
    if (next.closed) {
      if (missing) handlers.onMissed();
      failures.current = delivered.current ? 0 : failures.current + 1;
      const delay = failures.current ? Math.min(RECONNECT_MAX_DELAY_MS, RECONNECT_DELAY_MS * 2 ** (failures.current - 1)) : 0;
      reconnect.current = { at: Date.now() + delay };
      // The closing cursor is the backend's processed position: it is never adopted. A reset also drops
      // the page's own positions, so the next stream starts at the end and what happened in between is
      // not replayed.
      if (next.reset) {
        applied.current = "";
        taken.current = "";
        epoch.current += 1;
        handlers.onLost();
      }
      stream.current = undefined;
      setLive(false);
      setEnd(next.error || current.current.fallbackEnd);
      handlers.onEnd();
      return;
    }
    if (missing && hole()) return;
    if (next.opened || next.events.length) {
      delivered.current = true;
      failures.current = 0;
    }
    try {
      handlers.onNotice(next);
    } catch {
      // Not applied: its cursor is not taken, and neither is any later one of this stream.
      hole();
      return;
    }
    if (next.cursor) taken.current = next.cursor;
  }, [hole]);

  // The listener lives as long as the panel's session and stops the window's stream when it goes. A
  // cursor belongs to its session, so another session starts over.
  useEffect(() => {
    let disposed = false;
    started.current = false;
    applied.current = "";
    taken.current = "";
    epoch.current += 1;
    delivered.current = false;
    failures.current = 0;
    reconnect.current = undefined;
    stream.current = undefined;
    held.current = [];
    broken.current = false;
    resyncs.current = [];
    setLive(false);
    setEnd("");
    setConnection(undefined);
    const off = onHubEvent(next => {
      if (disposed || next.sessionId !== sessionId || next.stream <= floor.current) return;
      if (stream.current === undefined) {
        if (held.current.length < MAX_HELD_NOTICES) held.current.push(next);
        else heldOverflow.current = true;
        return;
      }
      if (next.stream === stream.current) take(next);
    });
    return () => { disposed = true; off(); void bridge.stopHubEvents().catch(() => undefined); };
  }, [sessionId, take]);

  // Each connection replaces the window's stream with one resuming after the applied cursor.
  useEffect(() => {
    if (!connection) return;
    let disposed = false;
    delivered.current = false;
    stream.current = undefined;
    held.current = [];
    heldOverflow.current = false;
    lastSeq.current = 0;
    broken.current = false;
    bridge.startHubEvents(sessionId, connection.after)
      .then(id => {
        if (disposed) return;
        if (!id) {
          // No stream was started (a host without one): the panel polls.
          held.current = [];
          heldOverflow.current = false;
          setLive(false);
          return;
        }
        reconnect.current = undefined;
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
          take(next);
        }
        // Held notices were dropped: a hole in this stream.
        if (overflow && stream.current === id && !broken.current) hole();
      })
      .catch(cause => {
        if (disposed) return;
        // SR-02 B1: a failed StartHubEvents must clear stream state and schedule bounded exponential
        // backoff reconnect instead of leaving started=true with no retry timer forever.
        held.current = [];
        heldOverflow.current = false;
        stream.current = undefined;
        broken.current = false;
        setLive(false);
        failures.current += 1;
        const delay = Math.min(RECONNECT_MAX_DELAY_MS, RECONNECT_DELAY_MS * 2 ** (failures.current - 1));
        reconnect.current = { at: Date.now() + delay };
        current.current.handlers.onError(cause);
      });
    return () => { disposed = true; };
  }, [sessionId, connection, take, hole]);

  /** Called as a read of Core's view begins: the token names what a successful read will cover. */
  const beginRead = useCallback((): HubReadToken => ({ session: sessionId, epoch: epoch.current, cursor: taken.current }), [sessionId]);

  /**
   * The panel read its view. A token from `beginRead` promotes what that read covered to the applied
   * cursor. The first read starts the stream; a later one restarts an ended stream once its delay has passed.
   */
  const viewRead = useCallback((token?: HubReadToken) => {
    if (token && token.session === sessionId && token.epoch === epoch.current && token.cursor) applied.current = token.cursor;
    const pending = reconnect.current;
    if (!started.current) {
      started.current = true;
      setConnection({ after: applied.current, attempt: 0 });
    } else if (pending && Date.now() >= pending.at) {
      reconnect.current = undefined;
      setConnection(previous => ({ after: applied.current, attempt: (previous?.attempt ?? 0) + 1 }));
    }
  }, [sessionId]);

  const getAppliedCursor = useCallback(() => applied.current, []);

  const advanceReconciledCursor = useCallback((token: HubReadToken, nextCursor: string) => {
    if (!nextCursor || token.session !== sessionId || token.epoch !== epoch.current || broken.current) return;
    taken.current = nextCursor;
    applied.current = nextCursor;
  }, [sessionId]);

  const handleHistoryReset = useCallback((token: HubReadToken) => {
    if (token.session !== sessionId || token.epoch !== epoch.current) return;
    applied.current = "";
    taken.current = "";
    epoch.current += 1;
    current.current.handlers.onLost();
  }, [sessionId]);

  return { live, end, beginRead, viewRead, getAppliedCursor, advanceReconciledCursor, handleHistoryReset };
}
