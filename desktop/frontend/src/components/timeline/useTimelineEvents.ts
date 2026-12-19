import { useCallback, useEffect, useRef, useState } from "react";
import { bridge, onRuntimeEvent } from "../../lib/bridge";
import type { HostEvent, RuntimeEvent } from "../../types";
import { compareEvents, eventKey, isTimelineEvent } from "./timeline-model";

export const WINDOW_EVENTS = 500;
export const WINDOW_BYTES = 2 * 1024 * 1024;
const PAGE = 1000;
const SEARCH_PAGE = 200;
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

/**
 * A Host history event as a timeline row's event. `order` is its position in the history read, which is
 * Core's order: the Host's cursor is opaque and only ever handed back, so rows are ordered by the read.
 * The Host carries no correlation id; a tool event's call is its payload's `toolCallId`.
 */
export function historyEvent(event: HostEvent, order: number): RuntimeEvent {
  return {
    id: event.id, schemaVersion: event.schemaVersion, runId: event.runId, workerId: event.workerId, taskId: event.taskId,
    phase: event.phase, reliability: event.reliability === "durable" ? "durable" : undefined,
    seq: order, cursor: order, at: event.at, type: event.type, sessionId: event.sessionId, data: event.data,
  };
}

/**
 * One session's runtime events as a continuous window (module-2-agents DESIGN §14.6).
 *
 * Without a search the window is the session's durable history through the Host (events.history, DT-04c
 * CR-13), read to the newest page before any live notification joins, so the window never holds early
 * pages and live events with an unseen hole between them. Afterwards a poll continues from the Host's
 * cursor each second and repairs missed notifications. A live notification of a durable event only
 * triggers that read; a live-only event (no cursor: an edit, for example) joins the window as it arrives.
 * A cursor the Host cannot resume (retention, another instance) is a reset: the read starts again from the
 * beginning and ids dedupe the overlap.
 *
 * A search uses events.history.search instead. Core matches against redacted durable events, and the
 * poll alone brings new matches. A refusal is never retried through the other method.
 *
 * `live` off freezes what is shown once the history read has caught up; reading continues, and turning it
 * back on shows the current window.
 * A failed read keeps the window and stops until `retry`.
 */
export function useTimelineEvents(sessionId: string, search: string, workspaceGeneration?: number) {
  const [events, setEvents] = useState<RuntimeEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [trimmed, setTrimmed] = useState(false);
  const [pruned, setPruned] = useState(false);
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
    let after = "";
    let order = 0;
    let stash: RuntimeEvent[] = [];
    windowRef.current = [];
    setEvents([]); setLoading(true); setError(""); setTrimmed(false); setPruned(false);

    const merge = (incoming: RuntimeEvent[]) => {
      if (!incoming.length) return;
      const next = windowEvents(windowRef.current, incoming);
      windowRef.current = next.events;
      if (next.trimmed) setTrimmed(true);
      if (liveRef.current) setEvents(next.events);
    };

    // Both methods use opaque cursors and the same history reset semantics.
    const nextPage = async (): Promise<boolean> => {
      const page = search
        ? await bridge.resumeRuntimeEvents({ sessionId, search, after, limit: SEARCH_PAGE })
        : await bridge.eventsHistory(sessionId, after, PAGE);
      if (disposed) return false;
      if (page.reset) {
        if (!after) throw new Error(`the Host refused the start of the history (${page.reset})`);
        // The cursor cannot be resumed: read again from the start of what Core keeps.
        after = "";
        setTrimmed(true);
        return true;
      }
      const next = "cursor" in page ? page.cursor : page.nextCursor;
      if (page.hasMore && (!next || next === after)) throw new Error("the Host returned a page that does not advance the cursor");
      if (next) after = next;
      setPruned(Boolean(page.prunedThrough));
      merge(page.events.filter((event) => isTimelineEvent(event.type)).map((event) => historyEvent(event, ++order)));
      return page.hasMore;
    };

    // Pages from the cursor until there is no more. The first call is the history read.
    const read = async () => {
      if (disposed || reading || failed) return;
      reading = true;
      try {
        while (await nextPage()) {
          if (disposed) return;
        }
        if (disposed) return;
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
        failed = true;
        setError(String(cause));
      } finally {
        reading = false;
        if (!disposed) setLoading(false);
      }
    };
    resume.current = () => { failed = false; void read(); };

    let pending: RuntimeEvent[] = [];
    const unsubscribe = search ? () => undefined : onRuntimeEvent((event) => {
      if ((workspaceGeneration !== undefined && event.workspaceGeneration !== workspaceGeneration) ||
          event.sessionId !== sessionId || !isTimelineEvent(event.type)) return;
      if (event.cursor) {
        // A durable event: the history read brings it, in Core's order.
        if (caughtUp) void read();
        return;
      }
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
  }, [sessionId, search, workspaceGeneration, revision]);

  return {
    events, loading, error, trimmed, pruned, live, setLive,
    /** Continue after a failed read, from the cursor reached. */
    retry: () => resume.current(),
    /** Read the window again from the start. */
    reload: () => setRevision((value) => value + 1),
  };
}
