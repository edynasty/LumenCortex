import { useEffect, useRef, useState } from "react";
import { bridge, onRuntimeEvent } from "../../lib/bridge";
import type { RunSnapshot, RuntimeEvent, RuntimeEventPage, RuntimeEventQuery, WorkerTree } from "../../types";

const MAX_EVENTS = 500;
const MAX_BYTES = 2 * 1024 * 1024;
const encoder = new TextEncoder();

export function boundedEvents(previous: RuntimeEvent[], incoming: RuntimeEvent[]) {
  const merged = new Map(previous.map(event => [event.id ?? `${event.sessionId}:${event.seq}`, event]));
  for (const event of incoming) merged.set(event.id ?? `${event.sessionId}:${event.seq}`, event);
  const sorted = [...merged.values()].sort((a, b) => a.at.localeCompare(b.at) || (a.cursor ?? a.seq) - (b.cursor ?? b.seq));
  let bytes = 0;
  let start = sorted.length;
  while (start > 0 && sorted.length - start < MAX_EVENTS) {
    const size = encoder.encode(JSON.stringify(sorted[start - 1])).byteLength;
    if (bytes + size > MAX_BYTES) break;
    bytes += size;
    start--;
  }
  return { events: sorted.slice(start), trimmed: start > 0 };
}

export function useExecutionInspector(rootSessionId: string, sessionId: string, filters: Omit<RuntimeEventQuery, "sessionId" | "after" | "limit">) {
  const [events, setEvents] = useState<RuntimeEvent[]>([]);
  const [output, setOutput] = useState<RuntimeEvent[]>([]);
  const [snapshot, setSnapshot] = useState<RunSnapshot>();
  const [tree, setTree] = useState<WorkerTree>();
  const [page, setPage] = useState<RuntimeEventPage>();
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [trimmed, setTrimmed] = useState(false);
  const [live, setLive] = useState(true);
  const [revision, setRevision] = useState(0);
  const readMore = useRef<() => void>(() => undefined);
  const filterKey = JSON.stringify(filters);

  useEffect(() => {
    let disposed = false;
    let reading = false;
    let failed = false;
    let hasMore = true;
    let cursor = 0;
    let pending: RuntimeEvent[] = [];
    let pendingOutput: RuntimeEvent[] = [];
    let visible: RuntimeEvent[] = [];
    const queryFilters: typeof filters = JSON.parse(filterKey);
    setEvents([]); setOutput([]); setPage(undefined); setSnapshot(undefined);
    setError(""); setLoading(true); setTrimmed(false);
    const merge = (rows: RuntimeEvent[]) => {
      const next = boundedEvents(visible, rows);
      visible = next.events;
      if (next.trimmed) setTrimmed(true);
      setEvents(visible);
    };
    const readPage = async () => {
      if (disposed || reading || failed) return;
      reading = true;
      try {
        const next = await bridge.resumeRuntimeEvents({ ...queryFilters, sessionId, after: cursor, limit: 200 });
        if (disposed) return;
        cursor = next.cursor; hasMore = next.hasMore;
        merge(next.events); setPage(next);
        const [state, workers] = await Promise.all([bridge.runSnapshot(sessionId), bridge.workerTree(rootSessionId)]);
        if (!disposed) { setSnapshot(state); setTree(workers); }
      } catch (cause) {
        if (!disposed) { failed = true; setError(String(cause)); }
      } finally {
        reading = false;
        if (!disposed) setLoading(false);
      }
    };
    readMore.current = () => { void readPage(); };
    const unsubscribe = onRuntimeEvent(event => {
      if (!live || failed || event.sessionId !== sessionId) return;
      if (event.type.endsWith(".output") || event.type === "llm.delta") {
        pendingOutput.push(event);
        if (pendingOutput.length > MAX_EVENTS) pendingOutput.shift();
      } else if ((!queryFilters.type || queryFilters.type === event.type)
        && (!queryFilters.runId || queryFilters.runId === event.runId)
        && (!queryFilters.taskId || queryFilters.taskId === event.taskId)
        && (!queryFilters.workerId || queryFilters.workerId === event.workerId)
        && (!queryFilters.search || JSON.stringify(event).toLowerCase().includes(queryFilters.search.toLowerCase()))) {
        pending.push(event);
        if (pending.length > MAX_EVENTS) pending.shift();
      }
    });
    // A live notification never advances the durable cursor. Poll repairs missed notifications.
    const flush = window.setInterval(() => {
      if (pending.length) { const batch = pending; pending = []; merge(batch); }
      if (pendingOutput.length) {
        const batch = pendingOutput; pendingOutput = [];
        setOutput(current => boundedEvents(current, batch).events);
      }
    }, 100);
    const recovery = window.setInterval(() => { if (live && !hasMore) void readPage(); }, 1000);
    void readPage();
    return () => { disposed = true; unsubscribe(); window.clearInterval(flush); window.clearInterval(recovery); };
  }, [rootSessionId, sessionId, filterKey, revision, live]);

  return { events, output, snapshot, tree, page, error, loading, trimmed, live, setLive,
    refresh: () => setRevision(value => value + 1), more: () => readMore.current() };
}
