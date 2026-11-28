import { useCallback, useEffect, useRef, useState } from "react";
import { bridge, onHubEvent } from "../../lib/bridge";
import type { HubEventNotice } from "../../lib/hub-types";

/** A stream that ended without delivering anything is restarted after this delay, doubled each time. */
const RECONNECT_DELAY_MS = 1000;
const RECONNECT_MAX_DELAY_MS = 30000;

type Handlers = {
  /** A delivery of the live stream: its events, cursor and any gap. */
  onNotice: (next: HubEventNotice) => void;
  /** The stream ended without the panel stopping it; the panel reads its view instead. */
  onEnd: () => void;
  /** The stream could not be started. */
  onError: (cause: unknown) => void;
};

/**
 * The window's Hub event stream for one session. It starts at the cursor of the first view the panel
 * read (`viewRead`), then resumes after the last event a stream delivered. A stream that ended without
 * delivering anything restarts from the newer of its cursor and the view's (Core's answer to an expired
 * cursor is to reload the projection), and only after a delay that doubles each time, so a stream Core
 * keeps closing cannot become a reconnect loop. Restarts happen on a view read, which the panel's poll
 * keeps doing while the stream is down.
 */
export function useHubStream(sessionId: string, fallbackEnd: string, handlers: Handlers) {
  const [live, setLive] = useState(false);
  // Why the last stream ended, while the panel polls instead.
  const [end, setEnd] = useState("");
  // The stream to run: the cursor it resumes after. A new value replaces the window's stream.
  const [connection, setConnection] = useState<{ after: number; attempt: number }>();
  const started = useRef(false);
  const cursor = useRef(0);
  const delivered = useRef(false);
  const failures = useRef(0);
  const reconnect = useRef<{ at: number; fromView: boolean }>();
  const current = useRef({ handlers, fallbackEnd });
  current.current = { handlers, fallbackEnd };

  // The listener lives as long as the panel and stops the window's stream when it goes.
  useEffect(() => {
    let disposed = false;
    const off = onHubEvent(next => {
      if (disposed || next.sessionId !== sessionId) return;
      if (next.closed) {
        failures.current = delivered.current ? 0 : failures.current + 1;
        const delay = failures.current ? Math.min(RECONNECT_MAX_DELAY_MS, RECONNECT_DELAY_MS * 2 ** (failures.current - 1)) : 0;
        reconnect.current = { at: Date.now() + delay, fromView: !delivered.current };
        setLive(false);
        setEnd(next.error || current.current.fallbackEnd);
        current.current.handlers.onEnd();
        return;
      }
      cursor.current = Math.max(cursor.current, next.cursor);
      if (next.events.length) delivered.current = true;
      current.current.handlers.onNotice(next);
    });
    return () => { disposed = true; off(); void bridge.stopHubEvents().catch(() => undefined); };
  }, [sessionId]);

  // Each connection replaces the window's stream with one resuming after its cursor.
  useEffect(() => {
    if (!connection) return;
    let disposed = false;
    delivered.current = false;
    bridge.startHubEvents(sessionId, connection.after)
      .then(value => {
        if (disposed) return;
        setLive(Boolean(value));
        if (value) setEnd("");
      })
      .catch(cause => { if (!disposed) current.current.handlers.onError(cause); });
    return () => { disposed = true; };
  }, [sessionId, connection]);

  /** The panel read a view at this cursor: the first starts the stream, a later one restarts an ended stream once its delay has passed. */
  const viewRead = useCallback((viewCursor: number) => {
    const pending = reconnect.current;
    if (!started.current) {
      started.current = true;
      cursor.current = viewCursor;
      setConnection({ after: viewCursor, attempt: 0 });
    } else if (pending && Date.now() >= pending.at) {
      reconnect.current = undefined;
      const after = pending.fromView ? Math.max(cursor.current, viewCursor) : cursor.current;
      cursor.current = after;
      setConnection(previous => ({ after, attempt: (previous?.attempt ?? 0) + 1 }));
    }
  }, []);

  return { live, end, viewRead };
}
