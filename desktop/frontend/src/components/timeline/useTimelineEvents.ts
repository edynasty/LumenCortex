import { useCallback, useEffect, useRef, useState } from "react";
import { bridge, onRuntimeEvent } from "../../lib/bridge";
import type { RuntimeEvent } from "../../types";
import { compareEvents, eventKey, isTimelineEvent } from "./timeline-model";

export const WINDOW_EVENTS = 500;
export const WINDOW_BYTES = 2 * 1024 * 1024;
const PAGE = 1000;
const POLL_MS = 1000;
const FLUSH_MS = 100;
const encoder = new TextEncoder();

/**
 * The newest window of a merged event set: deduplicated by event id, in order, at most WINDOW_EVENTS
 * records and WINDOW_BYTES of UTF-8. `trimmed` says older records were dropped.
 */
export function windowEvents(previous: RuntimeEvent[], incoming: RuntimeEvent[]): { events: RuntimeEvent[]; trimmed: boolean } {
  const merged = new Map(previous.map((event) => [eventKey(event), event]));
  for (const event of incoming) merged.set(eventKey(event), event);
  const sorted = [...merged.values()].sort(compareEvents);
  let bytes = 0;
  let start = sorted.length;
  while (start > 0 && sorted.length - start < WINDOW_EVENTS) {
    const size = encoder.encode(JSON.stringify(sorted[start - 1])).byteLength;
    if (bytes + size > WINDOW_BYTES) break;
    bytes += size;
    start--;
  }
  return { events: sorted.slice(start), trimmed: start > 0 };
}

function cursorExpired(cause: unknown): boolean {
  return String(cause).includes("cursor expired");
}

/**
 * One session's runtime events as a continuous window (module-2-agents DESIGN §14.6). History is read
 * from Core's durable cursor to the newest page before any live notification joins, so the window never
 * holds early pages and live events with an unseen hole between them. Afterwards a poll continues from
 * the cursor each second and repairs missed notifications; a live notification never advances the
 * cursor. With a search, Core does the matching and the poll alone brings new matches.
 *
 * `live` off freezes what is shown once the history read has caught up; reading continues, and turning it
 * back on shows the current window.
 * A failed read keeps the window and stops until `retry`.
 */
export function useTimelineEvents(sessionId: string, search: string) {
  const [events, setEvents] = useState<RuntimeEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [trimmed, setTrimmed] = useState(false);
  const [prunedThrough, setPrunedThrough] = useState(0);
  const [live, setLiveState] = useState(true);
  const [revision, setRevision] = useState(0);
  const liveRef = useRef(true);
  const windowRef = useRef<RuntimeEvent[]>([]);
  const resume = useRef<() => void>(() => undefined);

  const setLive = useCallback((value: boolean) => {
    liveRef.current = value;
    setLiveState(value);
    if (value) setEvents(windowRef.current);
  }, []);

  useEffect(() => {
    let disposed = false;
    let reading = false;
    let failed = false;
    let caughtUp = false;
    let cursor = 0;
    let stash: RuntimeEvent[] = [];
    windowRef.current = [];
    setEvents([]); setLoading(true); setError(""); setTrimmed(false); setPrunedThrough(0);

    const merge = (incoming: RuntimeEvent[]) => {
      if (!incoming.length) return;
      const next = windowEvents(windowRef.current, incoming);
      windowRef.current = next.events;
      if (next.trimmed) setTrimmed(true);
      if (liveRef.current) setEvents(next.events);
    };

    // Pages from the cursor until Core says there is no more. The first call is the history read.
    const read = async () => {
      if (disposed || reading || failed) return;
      reading = true;
      let again = false;
      try {
        for (;;) {
          const page = await bridge.resumeRuntimeEvents({ sessionId, search: search || undefined, after: cursor, limit: PAGE });
          if (disposed) return;
          if (page.hasMore && page.cursor <= cursor) throw new Error("Core returned a page that does not advance the cursor");
          cursor = Math.max(cursor, page.cursor);
          setPrunedThrough(page.prunedThrough);
          merge(page.events.filter((event) => isTimelineEvent(event.type)));
          if (!page.hasMore) break;
        }
        if (!caughtUp) {
          caughtUp = true;
          const held = stash;
          stash = [];
          merge(held);
          // A new read (another session, a search, a reload) is shown even while live is off: live off
          // freezes the list being read, it does not keep showing the empty list the read started from.
          setEvents(windowRef.current);
        }
        setError("");
      } catch (cause) {
        if (disposed) return;
        if (cursorExpired(cause) && cursor > 0) {
          // Retention passed the cursor: read again at once from the start of what Core keeps (the
          // history read has not caught up yet, so no poll would). Ids dedupe the overlap.
          cursor = 0;
          setTrimmed(true);
          again = true;
        } else {
          failed = true;
          setError(String(cause));
        }
      } finally {
        reading = false;
        if (!disposed) setLoading(false);
      }
      if (again && !disposed) void read();
    };
    resume.current = () => { failed = false; void read(); };

    let pending: RuntimeEvent[] = [];
    const unsubscribe = search ? () => undefined : onRuntimeEvent((event) => {
      if (event.sessionId !== sessionId || !isTimelineEvent(event.type)) return;
      if (!caughtUp) {
        stash.push(event);
        if (stash.length > WINDOW_EVENTS) stash.shift();
      } else {
        pending.push(event);
      }
    });
    const flush = window.setInterval(() => {
      if (!pending.length) return;
      const batch = pending;
      pending = [];
      merge(batch);
    }, FLUSH_MS);
    const poll = window.setInterval(() => { if (caughtUp) void read(); }, POLL_MS);
    void read();
    return () => { disposed = true; unsubscribe(); window.clearInterval(flush); window.clearInterval(poll); };
  }, [sessionId, search, revision]);

  return {
    events, loading, error, trimmed, prunedThrough, live, setLive,
    /** Continue after a failed read, from the cursor reached. */
    retry: () => resume.current(),
    /** Read the window again from the start. */
    reload: () => setRevision((value) => value + 1),
  };
}
