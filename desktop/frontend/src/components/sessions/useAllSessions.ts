import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { Session } from "../../types";
import { mergeSessions } from "./sessions-model";

/** The Host caps one page of session rows at 200 (hostapi.MaxPageItems). */
export const SESSIONS_PAGE = 200;
/** The most All Sessions reads; the page says so when a project has more. */
export const SESSIONS_MAX = 5000;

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
   * Drops sessions Core deleted. The live window cannot report one older than its oldest entry
   * (mergeSessions), so the delete dialog's result is applied here instead of re-reading every page.
   */
  forget: (sessionIds: readonly string[]) => void;
};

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
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (!enabled || !workspace) return;
    let cancelled = false;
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
        // Capped when a row was dropped or Core has more: a last page that crosses the bound is cut
        // without a next token (HB-D15).
        setFetched({ workspace, sessions: sessions.slice(0, SESSIONS_MAX), capped: more || sessions.length > SESSIONS_MAX });
      } catch {
        if (!cancelled) setFailed(workspace);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [enabled, workspace, attempt]);

  useEffect(() => {
    for (const session of live) seenLive.current.ids.add(session.id);
  }, [live]);

  const ownFetched = fetched?.workspace === workspace ? fetched : null;
  // Run events replace the live window many times a second while a thread streams; a hidden tab skips the merge.
  const sessions = useMemo(
    () => (enabled ? mergeSessions(ownFetched?.sessions ?? [], live, seenLive.current.ids, liveMore) : []),
    [enabled, ownFetched, live, liveMore],
  );

  const reload = useCallback(() => setAttempt((value) => value + 1), []);
  const forget = useCallback((ids: readonly string[]) => {
    if (ids.length === 0) return;
    const gone = new Set(ids);
    setFetched((current) => current && { ...current, sessions: current.sessions.filter((session) => !gone.has(session.id)) });
  }, []);

  // A re-read keeps the rows it has on screen: only a first read is "loading".
  const status: AllSessionsStatus = failed && failed === workspace ? "error" : ownFetched ? "ready" : "loading";
  return { sessions, status, capped: ownFetched?.capped ?? false, stale: status === "error" && ownFetched !== null, reload, forget };
}
