import { useEffect, useMemo, useState } from "react";
import { bridge } from "../../lib/bridge";
import { useContextOwnerEpoch } from "../../lib/context-graph-store";
import { onSessionInvalidated } from "../../lib/session-invalidation";
import type { RuntimeEvent } from "../../types";
import { recentStats, sessionLedger, type SessionReceipts } from "./session-stats";

// Only mounted in the open statistics popover or inspector. Never read history on each token.
export function useSessionReceipts(sessionId: string, events: readonly RuntimeEvent[], requests?: number, refresh = 0) {
  const epoch = useContextOwnerEpoch();
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    if (sessionId) return onSessionInvalidated(sessionId, () => setRevision(n => n + 1));
  }, [sessionId]);
  const source = useMemo(() => ({ ledger: sessionLedger(sessionId) }), [sessionId, epoch, refresh, revision]);
  const [result, setResult] = useState<{ source: typeof source; loaded: boolean }>();
  useEffect(() => {
    if (!sessionId) return;
    let disposed = false;
    const read = async () => {
      let after = "";
      // Bound IPC even if a busy session keeps growing or the Host stops advancing its cursor.
      for (let pageIndex = 0; pageIndex < 50; pageIndex++) {
        const page = await bridge.eventsHistory(sessionId, after, 200);
        if (disposed || page.reset) return false;
        source.ledger.append(page.events);
        if (!page.hasMore) return true;
        if (!page.nextCursor || page.nextCursor === after) return false;
        after = page.nextCursor;
      }
      return false;
    };
    void read().catch(() => false).then(loaded => {
      if (!disposed) setResult({ source, loaded });
    });
    return () => { disposed = true; };
  }, [source, sessionId]);

  const loaded = result?.source === source ? result.loaded : undefined;
  const last = events.findLast(e => e.sessionId === sessionId && (e.type === "llm.complete" || e.type === "tool.start" ||
    e.type === "tool.end" || e.type === "provider.retry" || e.type === "budget.spend" || e.type === "checkpoint.saved" || e.type === "run.stopped"));
  const [snapshot, setSnapshot] = useState<{ source: typeof source; data: SessionReceipts; requests?: number; seq?: number }>();
  useEffect(() => {
    if (!loaded || (snapshot?.source === source && snapshot.requests === requests && snapshot.seq === last?.seq)) return;
    source.ledger.append(events);
    setSnapshot({ source, data: source.ledger.snapshot(requests), requests, seq: last?.seq });
  }, [source, loaded, requests, events, last, snapshot]);
  const totals = loaded && snapshot?.source === source && snapshot.requests === requests ? snapshot.data : undefined;
  const recent = useMemo(() => totals?.recent ?? recentStats(events, sessionId, requests), [totals, events, sessionId, requests]);
  return { totals, recent, failed: loaded === false, loading: loaded == null };
}
