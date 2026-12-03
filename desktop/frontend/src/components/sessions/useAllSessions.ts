import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { Session } from "../../types";
import { mergeSessions } from "./sessions-model";

/** The Host caps one page of session rows at 200 (hostapi.MaxPageItems). */
export const SESSIONS_PAGE = 200;
export const SESSIONS_MAX = 5000;
export const TOMBSTONE_MAX = 2000;
const MAX_TOMBSTONE_WORKSPACES = 16;

export type AllSessionsStatus = "loading" | "ready" | "error";

type Input = {
  enabled: boolean;
  workspace: string;
  workspaceGeneration?: number;
  /** Sequence of the already-validated WorkspaceState publication, not a prop/reference counter. */
  liveRevision?: number;
  live: readonly Session[];
  /** A short Host page is not necessarily complete. */
  liveMore?: boolean;
};

export type AllSessions = {
  sessions: Session[];
  status: AllSessionsStatus;
  capped: boolean;
  stale: boolean;
  reload: () => void;
  forget: (sessionIds: readonly string[], targetWorkspace?: string) => void;
};

type Projection = { owner: string; sessions: Session[]; capped: boolean };
type Fence = { ids: Set<string>; through?: number; overflow: boolean };
const EMPTY_ROWS: readonly Session[] = [];

export function useAllSessions({ enabled, workspace, workspaceGeneration, liveRevision, live, liveMore = false }: Input): AllSessions {
  const owner = `${workspace}\0${workspaceGeneration ?? 0}`;
  const [fetched, setFetched] = useState<Projection | null>(null);
  const [failed, setFailed] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [revision, repaint] = useState(0);
  const read = useRef(0);
  const fences = useRef(new Map<string, Fence>());
  const active = useRef({ owner, workspace, liveRevision });
  const reading = useRef(false);
  active.current = { owner, workspace, liveRevision };
  const seen = useRef({ owner, ids: new Set<string>() });
  if (seen.current.owner !== owner) seen.current = { owner, ids: new Set() };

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
        setFetched({ owner, sessions: visible.slice(0, SESSIONS_MAX), capped: Boolean(token) || visible.length > SESSIONS_MAX });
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
    for (const session of effectiveLive) {
      if (seen.current.ids.size >= SESSIONS_MAX) break;
      seen.current.ids.add(session.id);
    }
    if (fence && !reading.current && liveRevision !== undefined && fence.through !== undefined && liveRevision > fence.through) {
      fences.current.delete(workspace);
      repaint((n) => n + 1);
    }
  }, [workspace, owner, effectiveLive, liveRevision, fence, ownFetched, failed]);

  const { sessions, capped } = useMemo(() => {
    void revision;
    if (!enabled) return { sessions: [], capped: false };
    const visible = (rows: readonly Session[]) => fence?.ids.size ? rows.filter((row) => !fence.ids.has(row.id)) : rows;
    const merged = mergeSessions(visible(ownFetched?.sessions ?? EMPTY_ROWS), visible(effectiveLive), invalidLive ? new Set() : seen.current.ids, liveMore);
    return { sessions: merged.slice(0, SESSIONS_MAX), capped: Boolean(ownFetched?.capped) || merged.length > SESSIONS_MAX };
  }, [enabled, revision, ownFetched, effectiveLive, fence, invalidLive, liveMore]);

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
    setFetched((prev) => prev?.owner === current.owner
      ? (next.overflow ? null : { ...prev, sessions: prev.sessions.filter((row) => !gone.has(row.id)) })
      : prev);
    repaint((n) => n + 1);
    if (next.overflow || current.liveRevision !== undefined) reload();
  }, [reload]);

  const status = failed === owner ? "error" : ownFetched ? "ready" : "loading";
  return { sessions, capped, status, stale: status === "error" && ownFetched !== null, reload, forget };
}
