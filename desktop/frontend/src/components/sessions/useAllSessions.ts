import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { Session } from "../../types";
import { mergeSessions } from "./sessions-model";

/** The Host caps one page of session rows at 200 (hostapi.MaxPageItems). */
export const SESSIONS_PAGE = 200;
export const SESSIONS_MAX = 5000;
export const TOMBSTONE_MAX = 2000;
const MAX_TOMBSTONE_WORKSPACES = 16;
const MEMBERSHIP_BATCH = 50;

export type AllSessionsStatus = "loading" | "ready" | "error";

type Input = {
  enabled: boolean;
  workspace: string;
  workspaceGeneration?: number;
  /** Sequence of the already-validated WorkspaceState publication, not a prop/reference counter. */
  liveRevision?: number;
  live: readonly Session[];
};

export type AllSessions = {
  sessions: Session[];
  status: AllSessionsStatus;
  capped: boolean;
  stale: boolean;
  reload: () => void;
  forget: (sessionIds: readonly string[], targetWorkspace?: string) => void;
};

type Projection = { owner: string; read: number; sessions: Session[]; capped: boolean };
type Fence = { ids: Set<string>; through?: number; overflow: boolean };
const EMPTY_ROWS: readonly Session[] = [];

export function useAllSessions({ enabled, workspace, workspaceGeneration, liveRevision, live }: Input): AllSessions {
  const owner = `${workspace}\0${workspaceGeneration ?? 0}`;
  const [fetched, setFetched] = useState<Projection | null>(null);
  const [failed, setFailed] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [revision, repaint] = useState(0);
  const read = useRef(0);
  const fences = useRef(new Map<string, Fence>());
  const active = useRef({ owner, workspace, liveRevision, live, enabled });
  const reading = useRef(false);
  active.current = { owner, workspace, liveRevision, live, enabled };
  const known = useRef({ owner, rows: new Map<string, Session>(), seenLive: new Set<string>() });
  if (known.current.owner !== owner) known.current = { owner, rows: new Map(), seenLive: new Set() };
  const confirmed = useRef<{ read: number; ids: Set<string> } | null>(null);

  useEffect(() => {
    if (!enabled || !workspace) return;
    const request = ++read.current;
    setFailed("");
    reading.current = true;
    void (async () => {
      const sessions: Session[] = [];
      const valid = () => request === read.current && active.current.owner === owner;
      try {
        let token = "";
        do {
          const page = await bridge.listSessions(SESSIONS_PAGE, token);
          if (!valid()) return;
          sessions.push(...page.sessions);
          token = page.nextPageToken ?? "";
        } while (token && sessions.length < SESSIONS_MAX);
        const ids = fences.current.get(workspace)?.ids;
        const visible = ids?.size ? sessions.filter((row) => !ids.has(row.id)) : sessions;
        setFetched({ owner, read: request, sessions: visible.slice(0, SESSIONS_MAX), capped: Boolean(token) || visible.length > SESSIONS_MAX });
      } catch {
        if (valid()) setFailed(owner);
      } finally {
        if (valid()) reading.current = false;
      }
    })();
    return () => { if (read.current === request) { ++read.current; reading.current = false; } };
  }, [enabled, workspace, owner, attempt]);

  const ownFetched = fetched?.owner === owner ? fetched : null;
  const fence = fences.current.get(workspace);
  // A window-controller revision newer than the deletion was published only after older live reads
  // were invalidated. Unstamped consumers cannot prove that; keep masking by ID until capacity
  // requires hiding their live projection. A failed reload does not make any live array trustworthy.
  const invalidLive = Boolean(fence?.overflow &&
    (liveRevision === undefined || fence.through === undefined || liveRevision <= fence.through));
  const effectiveLive = invalidLive ? EMPTY_ROWS : live;
  useEffect(() => {
    if (fence && !reading.current && liveRevision !== undefined && fence.through !== undefined && liveRevision > fence.through) {
      fences.current.delete(workspace);
      repaint((n) => n + 1);
    }
  }, [workspace, owner, effectiveLive, liveRevision, fence, ownFetched, failed]);

  const { sessions, capped } = useMemo(() => {
    void revision;
    if (!enabled) return { sessions: [], capped: false };
    const absences = confirmed.current?.read === ownFetched?.read ? confirmed.current?.ids : undefined;
    const pages = ownFetched?.sessions ?? EMPTY_ROWS;
    const merged = mergeSessions(
      known.current.rows.values(),
      absences?.size ? pages.filter((row) => !absences.has(row.id)) : pages,
      effectiveLive,
    );
    const visible = fence?.ids.size ? merged.filter((row) => !fence.ids.has(row.id)) : merged;
    return { sessions: visible.slice(0, SESSIONS_MAX), capped: Boolean(ownFetched?.capped) || visible.length > SESSIONS_MAX };
  }, [enabled, revision, ownFetched, effectiveLive, fence]);

  useEffect(() => {
    if (!enabled || !workspace) return;
    const cache = known.current;
    const liveIDs = new Set(effectiveLive.map((row) => row.id));
    const oldLive = cache.seenLive;
    const previous = cache.rows;
    cache.rows = new Map();
    cache.seenLive = new Set();
    for (const row of sessions) {
      cache.rows.set(row.id, row);
      if (liveIDs.has(row.id) || oldLive.has(row.id)) cache.seenLive.add(row.id);
    }
    if (!ownFetched || workspaceGeneration === undefined || invalidLive) return;
    if (confirmed.current?.read !== ownFetched.read) confirmed.current = { read: ownFetched.read, ids: new Set() };
    const observation = confirmed.current;
    const listed = new Set(ownFetched.sessions.map((row) => row.id));
    // An earlier live row can vanish while it is still in the cached page; an earlier listed row
    // can vanish from a newly stitched scan. Neither omission is proof of deletion.
    const candidates: string[] = [];
    for (const id of previous.keys()) {
      if (cache.rows.has(id) && !liveIDs.has(id) && (oldLive.has(id) || !listed.has(id))) candidates.push(id);
    }
    if (!candidates.length) return;
    const request = read.current;
    let cancelled = false;
    const valid = () => {
      const current = active.current;
      return !cancelled && request === read.current && current.owner === owner && current.enabled &&
        current.liveRevision === liveRevision && current.live === live;
    };
    void (async () => {
      const absent: string[] = [];
      for (let i = 0; i < candidates.length; i += MEMBERSHIP_BATCH) {
        const ids = candidates.slice(i, i + MEMBERSHIP_BATCH);
        try {
          const answer = await bridge.confirmSessionMembership(workspaceGeneration, ids);
          if (!valid()) return;
          // Go also validates the opaque workspace scope, before returning any entries.
          if (!Array.isArray(answer) || answer.length !== ids.length || !answer.every((item, index) =>
            item?.sessionId === ids[index] && (item.status === "present"
              ? typeof item.resourceRevision === "string" && item.resourceRevision.length > 0
              : (item.status === "absent" || item.status === "fenced" || item.status === "unknown") && !Object.hasOwn(item, "resourceRevision")))) continue;
          for (const item of answer) if (item.status === "absent") absent.push(item.sessionId);
        } catch {
          if (!valid()) return;
        }
      }
      if (!absent.length) return;
      for (const id of absent) {
        if (listed.has(id)) observation.ids.add(id);
        cache.rows.delete(id);
        cache.seenLive.delete(id);
      }
      repaint((n) => n + 1);
    })();
    return () => { cancelled = true; };
    // Membership publication only repaints; it must not start a new proof for the same observation.
  }, [enabled, workspace, workspaceGeneration, owner, ownFetched, effectiveLive, live, liveRevision, invalidLive]);

  const reload = useCallback(() => { ++read.current; setAttempt((n) => n + 1); }, []);
  const forget = useCallback((ids: readonly string[], targetWorkspace?: string) => {
    if (!ids.length) return;
    const current = active.current;
    const target = targetWorkspace ?? current.workspace;
    const activeTarget = target === current.workspace;
    const next = fences.current.get(target) ?? { ids: new Set<string>(), overflow: false };
    if (activeTarget) next.through = current.liveRevision;
    for (const id of ids) {
      if (next.ids.size >= TOMBSTONE_MAX && !next.ids.has(id)) {
        next.overflow = true;
        break;
      }
      next.ids.add(id);
    }
    fences.current.delete(target);
    fences.current.set(target, next);
    if (fences.current.size > MAX_TOMBSTONE_WORKSPACES) {
      // Only the active owner can have a publishable old read. Inactive owners will re-open and
      // re-read under a new generation; never discard the active owner to remember an old one.
      for (const key of fences.current.keys()) {
        if (key !== current.workspace) { fences.current.delete(key); break; }
      }
    }
    if (!activeTarget) return;
    const gone = new Set(ids);
    if (next.overflow) {
      known.current.rows.clear();
      known.current.seenLive.clear();
    } else {
      for (const id of gone) {
        known.current.rows.delete(id);
        known.current.seenLive.delete(id);
      }
    }
    setFetched((prev) => prev?.owner === current.owner
      ? (next.overflow ? null : { ...prev, sessions: prev.sessions.filter((row) => !gone.has(row.id)) })
      : prev);
    repaint((n) => n + 1);
    if (next.overflow || current.liveRevision !== undefined) reload();
  }, [reload]);

  const status = failed === owner ? "error" : ownFetched ? "ready" : "loading";
  return { sessions, capped, status, stale: status === "error" && ownFetched !== null, reload, forget };
}
