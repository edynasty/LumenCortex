import { useCallback, useEffect, useRef, useState } from "react";
import { bridge, onHubEvent } from "../../lib/bridge";
import type { HubEventNotice } from "../../lib/hub-types";

/** A stream that ended without delivering anything is restarted after this delay, doubled each time. */
const RECONNECT_DELAY_MS = 1000;
const RECONNECT_MAX_DELAY_MS = 30000;

type Handlers = {
  /** A delivery of the live stream: its events, cursor, any gap, and whether the view must be re-read. */
  onNotice: (next: HubEventNotice) => void;
  /** The stream ended without the panel stopping it; the panel reads its view instead. */
  onEnd: () => void;
  /** The stream could not be started. */
  onError: (cause: unknown) => void;
};

/**
 * The window's Hub event stream for one session, through the Host. The first view the panel reads starts
 * it at the end of the history (`viewRead`); its opening notice makes the panel read the view once more,
 * so nothing between the two is missed. Afterwards a stream resumes after the applied cursor of the last
 * notice. A stream that ended for a resync or a refused cursor does not resume that cursor: the panel
 * re-reads Core's view and the next stream starts at the end again. A stream that ended without opening is
 * restarted only after a delay that doubles each time, so a stream the Host keeps refusing cannot become a
 * reconnect loop. Restarts happen on a view read, which the panel's poll keeps doing while the stream is down.
 */
export function useHubStream(sessionId: string, fallbackEnd: string, handlers: Handlers) {
  const [live, setLive] = useState(false);
  // Why the last stream ended, while the panel polls instead.
  const [end, setEnd] = useState("");
  // The stream to run: the cursor it resumes after. A new value replaces the window's stream.
  const [connection, setConnection] = useState<{ after: string; attempt: number }>();
  const started = useRef(false);
  const cursor = useRef("");
  const delivered = useRef(false);
  const failures = useRef(0);
  const reconnect = useRef<{ at: number }>();
  const current = useRef({ handlers, fallbackEnd });
  current.current = { handlers, fallbackEnd };

  // The listener lives as long as the panel's session and stops the window's stream when it goes. A
  // cursor belongs to its session, so another session starts over.
  useEffect(() => {
    let disposed = false;
    started.current = false;
    cursor.current = "";
    delivered.current = false;
    failures.current = 0;
    reconnect.current = undefined;
    setConnection(undefined);
    const off = onHubEvent(next => {
      if (disposed || next.sessionId !== sessionId) return;
      if (next.closed) {
        failures.current = delivered.current ? 0 : failures.current + 1;
        const delay = failures.current ? Math.min(RECONNECT_MAX_DELAY_MS, RECONNECT_DELAY_MS * 2 ** (failures.current - 1)) : 0;
        reconnect.current = { at: Date.now() + delay };
        cursor.current = next.reset ? "" : next.cursor || cursor.current;
        setLive(false);
        setEnd(next.error || current.current.fallbackEnd);
        current.current.handlers.onEnd();
        return;
      }
      if (next.cursor) cursor.current = next.cursor;
      if (next.opened || next.events.length) delivered.current = true;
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

  /** The panel read its view: the first read starts the stream, a later one restarts an ended stream once its delay has passed. */
  const viewRead = useCallback(() => {
    const pending = reconnect.current;
    if (!started.current) {
      started.current = true;
      setConnection({ after: cursor.current, attempt: 0 });
    } else if (pending && Date.now() >= pending.at) {
      reconnect.current = undefined;
      setConnection(previous => ({ after: cursor.current, attempt: (previous?.attempt ?? 0) + 1 }));
    }
  }, []);

  return { live, end, viewRead };
}
