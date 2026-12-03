import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { Session } from "../../types";
import { mergeSessions } from "./sessions-model";

/** The Host caps one page of session rows at 200 (hostapi.MaxPageItems). */
export const SESSIONS_PAGE = 200;
/** The most All Sessions reads; the page says so when a project has more. */
export const SESSIONS_MAX = 5000;
/** Hard upper bound on un-reconciled tombstones kept per workspace (R3 C3). */
export const TOMBSTONE_MAX = 2000;
const MAX_TOMBSTONE_WORKSPACES = 16;

export type AllSessionsStatus = "loading" | "ready" | "error";

type Input = {
  /** The All Sessions tab is in front: (re)read Core's pages. Hidden, the hook keeps what it read. */
  enabled: boolean;
  workspace: string;
  /** The app's live window (Core's most recent sessions, refreshed by run events). */
  live: readonly Session[];
  /**
   * Core has more sessions than the live window holds (WorkspaceState.sessionsMore). The Host may end
   * a page short of its row count (its encoding budget), so the row count alone does not say the window
   * is complete (HB-D13).
   */
  liveMore?: boolean;
};

export type AllSessions = {
  sessions: Session[];
  status: AllSessionsStatus;
  /** The project has more sessions than SESSIONS_MAX; the oldest are not shown. */
  capped: boolean;
  /** The latest read failed, and an earlier complete read of this project is what the rows show. */
  stale: boolean;
  reload: () => void;
  /**
   * Drops sessions Core deleted from BOTH fetched pages and stale live projections (R2-SOL-05 / R3 C3).
   * Optional targetWorkspace lets a late delete receipt arriving after switching away from A update
   * A's tombstones without mutating the currently active workspace B.
   */
  forget: (sessionIds: readonly string[], targetWorkspace?: string) => void;
};

type TombstoneEntry = {
  /** Generation stamp when forget() was recorded. */
  gen: number;
  /** Live update sequence active when forget() was recorded; eviction requires a strictly newer live snapshot without the ID. */
  recordedLiveSeq: number;
  absentFromLive: boolean;
  absentFromFullLoad: boolean;
};

type WorkspaceTombstoneBucket = {
  gen: number;
  liveSeq: number;
  /** Loads with loadId <= minValidLoadId are discarded if capacity trimming dropped older inactive tombstones. */
  minValidLoadId: number;
  /** Exact stale live array reference invalidated when active tombstones overflow TOMBSTONE_MAX (R3-SOL-06). */
  invalidatedLive: readonly Session[] | null;
  inFlightLoads: Map<number, number>; // loadId -> startedGen
  entries: Map<string, TombstoneEntry>;
};

function getOrCreateBucket(
  store: Map<string, WorkspaceTombstoneBucket>,
  ws: string,
): WorkspaceTombstoneBucket {
  let bucket = store.get(ws);
  if (bucket) {
    // Refresh LRU order.
    store.delete(ws);
    store.set(ws, bucket);
    return bucket;
  }
  bucket = { gen: 0, liveSeq: 0, minValidLoadId: 0, invalidatedLive: null, inFlightLoads: new Map(), entries: new Map() };
  store.set(ws, bucket);
  while (store.size > MAX_TOMBSTONE_WORKSPACES) {
    const oldestKey = store.keys().next().value;
    if (oldestKey === undefined || oldestKey === ws) break;
    store.delete(oldestKey);
  }
  return bucket;
}

function hasOlderInFlightLoad(bucket: WorkspaceTombstoneBucket, gen: number): boolean {
  for (const startedGen of bucket.inFlightLoads.values()) {
    if (startedGen < gen) return true;
  }
  return false;
}

function pruneReconciledTombstones(
  bucket: WorkspaceTombstoneBucket,
  currentLiveIds: ReadonlySet<string>,
  currentFetchedIds: ReadonlySet<string>,
  currentLoadSeq: number,
): { overflowedActive: boolean } {
  // Pass 1 (R3-SOL-06): only evict a reconciled tombstone when it is ABSENT from the CURRENT live
  // and fetched projections (never trusting an earlier optimistic prune after stale live returned),
  // absent from a post-delete complete pagination, and no older in-flight load can still land.
  for (const [id, entry] of bucket.entries) {
    if (
      !currentLiveIds.has(id) &&
      !currentFetchedIds.has(id) &&
      entry.absentFromLive &&
      entry.absentFromFullLoad &&
      !hasOlderInFlightLoad(bucket, entry.gen)
    ) {
      bucket.entries.delete(id);
    }
  }
  // Pass 2 (R3-SOL-06): if over capacity, trim ONLY inactive entries (not in current live or fetched)
  // first, invalidating older in-flight loads so a trimmed ID cannot be resurrected by a late page.
  if (bucket.entries.size > TOMBSTONE_MAX) {
    let trimmedInactive = false;
    for (const id of bucket.entries.keys()) {
      if (bucket.entries.size <= TOMBSTONE_MAX) break;
      if (!currentLiveIds.has(id) && !currentFetchedIds.has(id)) {
        bucket.entries.delete(id);
        trimmedInactive = true;
      }
    }
    if (trimmedInactive) {
      bucket.minValidLoadId = Math.max(bucket.minValidLoadId, currentLoadSeq);
    }
  }
  // Pass 3 (R3-SOL-06): if active-projection tombstones themselves exceed TOMBSTONE_MAX, never
  // drop protection silently while keeping the untrusted projection. Signal caller to invalidate the
  // stale projection and trigger an authoritative reload, then cap memory to TOMBSTONE_MAX.
  if (bucket.entries.size > TOMBSTONE_MAX) {
    bucket.minValidLoadId = Math.max(bucket.minValidLoadId, currentLoadSeq);
    while (bucket.entries.size > TOMBSTONE_MAX) {
      const oldest = bucket.entries.keys().next().value;
      if (oldest === undefined) break;
      bucket.entries.delete(oldest);
    }
    return { overflowedActive: true };
  }
  return { overflowedActive: false };
}

/**
 * Every session of the project (module-2-agents DESIGN §3.3): Core's pages read to the end each time
 * the tab comes to the front, merged with the live window so a status change shows without polling.
 * A read for a project that is no longer open is dropped.
 */
export function useAllSessions({ enabled, workspace, live, liveMore = false }: Input): AllSessions {
  const [fetched, setFetched] = useState<{ workspace: string; sessions: Session[]; capped: boolean } | null>(null);
  // The project whose latest read failed; a read in progress clears it.
  const [failed, setFailed] = useState("");
  // Every id the live window has held for this project: one that leaves it early was deleted (sessions-model mergeSessions).
  const seenLive = useRef<{ workspace: string; ids: Set<string> }>({ workspace: "", ids: new Set() });
  if (seenLive.current.workspace !== workspace) seenLive.current = { workspace, ids: new Set() };
  // R2-SOL-05 / R3 C3: per-workspace deletion tombstones protect BOTH fetched pages and stale live
  // projections, survive A -> B -> A switches, and evict only once both a post-delete live snapshot
  // and a post-delete complete pagination confirm absence with no older in-flight loads remaining.
  const tombstonesByWorkspace = useRef<Map<string, WorkspaceTombstoneBucket>>(new Map());
  const loadSeqRef = useRef(0);
  const activeWorkspaceRef = useRef(workspace);
  activeWorkspaceRef.current = workspace;
  const currentLiveRef = useRef(live);
  currentLiveRef.current = live;
  const fetchedRef = useRef(fetched);
  fetchedRef.current = fetched;
  const [tombstoneVersion, setTombstoneVersion] = useState(0);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (!enabled || !workspace) return;
    let cancelled = false;
    const bucket = getOrCreateBucket(tombstonesByWorkspace.current, workspace);
    const loadId = ++loadSeqRef.current;
    const startedGen = bucket.gen;
    bucket.inFlightLoads.set(loadId, startedGen);
    setFailed("");
    void (async () => {
      const sessions: Session[] = [];
      try {
        // Core's page token continues the listing; its absence, not a short page, is the end.
        let token = "";
        let more = true;
        while (more && sessions.length < SESSIONS_MAX) {
          const page = await bridge.listSessions(SESSIONS_PAGE, token);
          if (cancelled) return;
          sessions.push(...page.sessions);
          token = page.nextPageToken ?? "";
          more = token !== "";
        }
        const currentBucket = getOrCreateBucket(tombstonesByWorkspace.current, workspace);
        currentBucket.inFlightLoads.delete(loadId);
        if (loadId <= currentBucket.minValidLoadId) {
          // Load started before a tombstone capacity trim/invalidation; discard rather than risking resurrection.
          return;
        }
        // Filter any session forgotten while this listing was in flight (SR-07) or still tombstoned.
        const visible = sessions.filter((session) => !currentBucket.entries.has(session.id));
        const visibleIds = new Set(visible.map((session) => session.id));
        const activeLive =
          activeWorkspaceRef.current === workspace && currentBucket.invalidatedLive !== currentLiveRef.current
            ? currentLiveRef.current
            : [];
        const currentLiveIds = new Set(activeLive.map((session) => session.id));
        // Only a complete listing (started at or after a tombstone's gen, not truncated) proves Core's
        // durable pages no longer contain the deleted session (R3 C3 provable eviction boundary).
        if (!more && sessions.length < SESSIONS_MAX) {
          const fetchedIds = new Set(sessions.map((session) => session.id));
          for (const [id, entry] of currentBucket.entries) {
            if (startedGen >= entry.gen && !fetchedIds.has(id)) {
              entry.absentFromFullLoad = true;
            }
          }
          pruneReconciledTombstones(currentBucket, currentLiveIds, visibleIds, loadSeqRef.current);
        }
        // Capped when a row was dropped or Core has more: a last page that crosses the bound is cut
        // without a next token (HB-D15).
        setFetched({
          workspace,
          sessions: visible.slice(0, SESSIONS_MAX),
          capped: more || visible.length > SESSIONS_MAX,
        });
      } catch {
        const currentBucket = tombstonesByWorkspace.current.get(workspace);
        currentBucket?.inFlightLoads.delete(loadId);
        if (!cancelled) setFailed(workspace);
      }
    })();
    return () => {
      cancelled = true;
      tombstonesByWorkspace.current.get(workspace)?.inFlightLoads.delete(loadId);
    };
  }, [enabled, workspace, attempt]);

  useEffect(() => {
    for (const session of live) seenLive.current.ids.add(session.id);
    if (!workspace) return;
    const bucket = tombstonesByWorkspace.current.get(workspace);
    if (!bucket) return;
    if (bucket.invalidatedLive !== null && bucket.invalidatedLive !== live) {
      bucket.invalidatedLive = null;
    }
    bucket.liveSeq += 1;
    const effectiveLive = bucket.invalidatedLive === live ? [] : live;
    const liveIds = new Set(effectiveLive.map((session) => session.id));
    for (const [id, entry] of bucket.entries) {
      if (liveIds.has(id)) {
        // R3-SOL-06: bidirectional absence tracking — a returning stale live snapshot cancels any
        // earlier optimistic prune so the tombstone stays armed until live truly stays clean.
        entry.absentFromLive = false;
      } else if (bucket.liveSeq > entry.recordedLiveSeq) {
        entry.absentFromLive = true;
      }
    }
    const currentFetchedIds = new Set(
      fetchedRef.current?.workspace === workspace ? fetchedRef.current.sessions.map((s) => s.id) : [],
    );
    pruneReconciledTombstones(bucket, liveIds, currentFetchedIds, loadSeqRef.current);
  }, [workspace, live]);

  const ownFetched = fetched?.workspace === workspace ? fetched : null;
  // Run events replace the live window many times a second while a thread streams; a hidden tab skips the merge.
  // SR-07 + R2-SOL-05 + R3-SOL-06: apply per-workspace tombstones to BOTH fetched AND live rows before merging,
  // exclude invalidated stale live projections when active tombstones overflowed TOMBSTONE_MAX,
  // then enforce SESSIONS_MAX and `capped` AFTER merging.
  const { sessions, capped } = useMemo(() => {
    void tombstoneVersion;
    if (!enabled) return { sessions: [] as Session[], capped: false };
    const bucket = workspace ? tombstonesByWorkspace.current.get(workspace) : undefined;
    const hasTombstones = Boolean(bucket && bucket.entries.size > 0);
    const effectiveLive = bucket && bucket.invalidatedLive === live ? ([] as readonly Session[]) : live;
    const visibleFetched = hasTombstones
      ? (ownFetched?.sessions ?? []).filter((session) => !bucket!.entries.has(session.id))
      : (ownFetched?.sessions ?? []);
    const visibleLive = hasTombstones
      ? effectiveLive.filter((session) => !bucket!.entries.has(session.id))
      : effectiveLive;
    const merged = mergeSessions(visibleFetched, visibleLive, seenLive.current.ids, liveMore);
    const overCap = merged.length > SESSIONS_MAX;
    return {
      sessions: overCap ? merged.slice(0, SESSIONS_MAX) : merged,
      capped: Boolean(ownFetched?.capped) || overCap,
    };
  }, [enabled, workspace, ownFetched, live, liveMore, tombstoneVersion]);

  const reload = useCallback(() => setAttempt((value) => value + 1), []);
  const forget = useCallback((ids: readonly string[], targetWorkspace?: string) => {
    if (ids.length === 0) return;
    const ws = targetWorkspace ?? activeWorkspaceRef.current;
    const gone = new Set(ids);
    let overflowedActive = false;
    if (ws) {
      const bucket = getOrCreateBucket(tombstonesByWorkspace.current, ws);
      const nextGen = ++bucket.gen;
      for (const id of ids) {
        bucket.entries.set(id, {
          gen: nextGen,
          recordedLiveSeq: bucket.liveSeq,
          absentFromLive: false,
          absentFromFullLoad: false,
        });
      }
      const isActiveWs = ws === activeWorkspaceRef.current;
      const effectiveLive =
        isActiveWs && bucket.invalidatedLive !== currentLiveRef.current ? currentLiveRef.current : [];
      const currentLiveIds = new Set(effectiveLive.map((s) => s.id));
      const currentFetchedIds = new Set(
        fetchedRef.current?.workspace === ws
          ? fetchedRef.current.sessions.filter((s) => !gone.has(s.id)).map((s) => s.id)
          : [],
      );
      const pruned = pruneReconciledTombstones(bucket, currentLiveIds, currentFetchedIds, loadSeqRef.current);
      overflowedActive = pruned.overflowedActive;
      if (overflowedActive && isActiveWs) {
        bucket.invalidatedLive = currentLiveRef.current;
      }
    }
    setFetched((current) => {
      if (!current || (ws && current.workspace !== ws)) return current;
      if (overflowedActive) return null;
      return { ...current, sessions: current.sessions.filter((session) => !gone.has(session.id)) };
    });
    if (!ws || ws === activeWorkspaceRef.current) {
      setTombstoneVersion((value) => value + 1);
      if (overflowedActive) {
        setAttempt((value) => value + 1);
      }
    }
  }, []);

  // A re-read keeps the rows it has on screen: only a first read is "loading".
  const status: AllSessionsStatus = failed && failed === workspace ? "error" : ownFetched ? "ready" : "loading";
  return { sessions, status, capped, stale: status === "error" && ownFetched !== null, reload, forget };
}
