/*
 * The All Sessions page (module-2-agents DESIGN §3), shown for route.kind === "sessions". Its controller
 * stays mounted while other pages are in front, so the search text and the sort survive a visit to a
 * thread; the folder and the layout are the tab's position.
 */
import { useDeferredValue, useEffect, useMemo, useState, type ReactNode } from "react";
import { agentName } from "../../app/agent-catalog";
import type { WorkspaceRoute } from "../../app/workspace-route";
import type { AppNotice } from "../../app/NoticeToast";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { phaseFolder } from "../../lib/session-phase";
import { sessionUI } from "../../lib/session-ui";
import { useNow } from "../../lib/use-now";
import type { AgentEntry, HarnessDescriptor, Session } from "../../types";
import { Button } from "../primitives/Button";
import { RegionBanner } from "../primitives/ContributionBoundary";
import { EmptyState } from "../primitives/EmptyState";
import { Icon } from "../primitives/Icon";
import { SessionsBoard, type BoardColumn } from "./SessionsBoard";
import { folderTitle, SessionsFolders } from "./SessionsFolders";
import { SessionsList } from "./SessionsList";
import { SessionsMap } from "./SessionsMap";
import { allTopics } from "./session-map";
import { sessionViewCopy } from "./session-view-copy";
import { SessionsBatchBar } from "./SessionsBatchBar";
import { SessionsPageBar } from "./SessionsPageBar";
import { boardColumns, folderCounts, sessionEntries, visibleEntries, type SessionsFolder, type SessionsLayout, type SessionsSort } from "./sessions-model";
import { sessionRowView, type SessionRowView } from "./session-row-view";
import { SESSIONS_MAX, useAllSessions } from "./useAllSessions";
import { useSessionMenu, type SessionMenuActions } from "./useSessionMenu";
import { useSessionsBatch, type UpdateSessions } from "./useSessionsBatch";
import "./sessions.css";

type Input = SessionMenuActions & {
  route: WorkspaceRoute;
  workspace: string;
  /** The app's live window of sessions. */
  sessions: Session[];
  workspaceGeneration?: number;
  liveRevision?: number;
  activeRunIds: ReadonlySet<string>;
  agents: readonly AgentEntry[];
  harnesses?: HarnessDescriptor[];
  labels: AppCopy;
  locale: Locale;
  onSetRoute: (route: WorkspaceRoute) => void;
  onOpenThread: (sessionId: string) => void;
  onNewTask: () => void;
  /** A batch from the list's selection (DESIGN §3.8), and the app notice that reports it. */
  onUpdateSessions: UpdateSessions;
  onNotice: (notice: AppNotice | null) => void;
};

export type SessionsPage = {
  content: ReactNode;
  /** Sessions Core deleted (the delete dialog finished): drop them from what the page has read. */
  forget: (sessionIds: readonly string[], targetWorkspace?: string) => void;
};

const SKELETON_ROWS = 6;
const SKELETON_CARDS = 3;

export function useSessionsPage(input: Input): SessionsPage {
  const { route, workspace, labels, locale, onSetRoute } = input;
  const enabled = route.kind === "sessions";
  const folder: SessionsFolder = route.kind === "sessions" ? route.folder : "all";
  const layout: SessionsLayout = route.kind === "sessions" ? route.layout : "list";

  // The field's text, and the query it stands for: an input method's unfinished text filters nothing.
  const [text, setText] = useState("");
  const [query, setQuery] = useState("");
  const [sort, setSort] = useState<SessionsSort>("updated");
  useEffect(() => {
    setText("");
    setQuery("");
  }, [workspace]);
  const deferredQuery = useDeferredValue(query);

  const all = useAllSessions({ enabled, workspace, workspaceGeneration: input.workspaceGeneration, liveRevision: input.liveRevision, live: input.sessions });
  const now = useNow(30_000);
  const entries = useMemo(() => sessionEntries(all.sessions, input.activeRunIds), [all.sessions, input.activeRunIds]);
  const counts = useMemo(() => folderCounts(entries), [entries]);
  const { entries: visible, count } = useMemo(() => {
    if (!enabled) return { entries: [], count: 0 };
    if (layout === "map" && folder === "all") return allTopics(entries, deferredQuery, sort, locale);
    const filtered = visibleEntries(entries, folder, deferredQuery, sort, locale);
    return { entries: filtered, count: filtered.length };
  }, [enabled, entries, folder, layout, deferredQuery, sort, locale]);
  const rows = useMemo(() => {
    const titles = new Map(entries.map((entry) => [entry.session.id, entry.title]));
    const agents = new Map(input.agents.map((agent) => [agent.id, agentName(agent, labels)]));
    const context = {
      workspace,
      labels,
      locale,
      now,
      titles,
      harnesses: input.harnesses,
      agentLabel: (id: string | undefined) => (id ? agents.get(id) ?? id : ""),
    };
    return visible.map((entry) => sessionRowView(entry, context));
  }, [visible, entries, input.agents, input.harnesses, workspace, labels, locale, now]);

  const menu = useSessionMenu(labels, input);
  const batch = useSessionsBatch({
    enabled, workspace, folder, layout, rows, labels, onUpdateSessions: input.onUpdateSessions, onNotice: input.onNotice,
  });

  if (!enabled) return { content: null, forget: all.forget };

  const go = (next: { folder?: SessionsFolder; layout?: SessionsLayout }) =>
    onSetRoute({ kind: "sessions", folder: next.folder ?? folder, layout: next.layout ?? layout });
  const open = (row: SessionRowView) => input.onOpenThread(row.id);
  const openMenu = (row: SessionRowView, at: { x: number; y: number }) => {
    const ui = sessionUI(row.session);
    menu.open({ id: row.id, title: row.title, pinned: ui.pinned, archived: ui.archived, active: row.phase === "running" }, at);
  };
  const clearQuery = () => {
    setText("");
    setQuery("");
  };

  const loading = all.status === "loading";
  const summary = loading
    ? labels.filesLoading
    : all.status === "error"
      ? all.stale ? labels.sessionsStale : labels.sessionsPartial
      : all.capped
        ? labels.sessionsCapped(SESSIONS_MAX)
        : labels.sessionsCount(count);

  let body: ReactNode;
  if (loading && entries.length === 0) {
    body = <SessionsSkeleton layout={layout} columns={boardColumns(folder).length} />;
  } else if (all.status === "ready" && entries.length === 0) {
    body = (
      <EmptyState
        icon={<Icon name="sessions" size={22} />}
        title={labels.sessionsEmpty}
        action={<Button variant="primary" size="sm" icon={<Icon name="newThread" size={13} />} onClick={input.onNewTask}>{labels.newTask}</Button>}
      />
    );
  } else if (all.status === "error" && entries.length === 0) {
    // A failed read with nothing merged in: the banner above carries the reason and Retry; there is no
    // query or folder to clear, so neither empty state applies (DESIGN §3.7).
    body = null;
  } else if (rows.length === 0 && (layout !== "board" || deferredQuery.trim())) {
    // The board keeps its columns for an empty folder (each says "None"); a search with no match does not.
    body = (
      <EmptyState
        icon={<Icon name="search" size={22} />}
        title={labels.sessionsNoMatch}
        action={query.trim()
          ? <Button size="sm" onClick={clearQuery}>{labels.clearFilter}</Button>
          : folder !== "all" && <Button size="sm" onClick={() => go({ folder: "all" })}>{labels.sessionsViewAll}</Button>}
      />
    );
  } else if (layout === "map") {
    body = (
      <SessionsMap key={`${workspace}\0${folder}\0${deferredQuery}`} rows={rows} folder={folder} locale={locale}
        labels={labels} menuId={menu.openId} onOpen={open} onMenu={openMenu} />
    );
  } else if (layout === "board") {
    const columns: BoardColumn[] = boardColumns(folder).map((column) => ({
      folder: column,
      title: folderTitle(column, labels),
      rows: rows.filter((row) => phaseFolder(row.phase) === column),
    // The unknown column shows only while it holds any (HB-UNK-01), unless it is the folder opened.
    })).filter((column) => column.folder !== "unknown" || column.rows.length > 0 || folder === "unknown");
    body = <SessionsBoard columns={columns} labels={labels} menuId={menu.openId} onOpen={open} onMenu={openMenu} />;
  } else {
    body = <SessionsList rows={rows} sort={sort} labels={labels} menuId={menu.openId} batch={batch} onOpen={open} onMenu={openMenu} onSort={setSort} />;
  }

  return {
    content: (
      <section ref={batch.rootRef} className="page sessions-page" aria-label={`${labels.allSessions}: ${folderTitle(folder, labels)}`}>
        <SessionsPageBar
          folders={<SessionsFolders folder={folder} counts={loading ? undefined : counts} labels={labels} onSelect={(next) => go({ folder: next })} />}
          text={text}
          sort={sort}
          layout={layout}
          mapLabel={sessionViewCopy[locale].map}
          summary={summary}
          // The folder in front counts them; a search and a read that is not whole have more to say.
          quiet={loading || (all.status === "ready" && !all.capped && !query.trim())}
          labels={labels}
          onText={(value, composing) => {
            setText(value);
            if (!composing) setQuery(value);
          }}
          onSort={setSort}
          onLayout={(next) => go({ layout: next })}
        />
        {all.status === "error" && <RegionBanner alert text={labels.sessionsLoadError} retry={{ label: labels.retry, run: all.reload }} />}
        {/* Changing layout fades the new view in without remounting the search field. */}
        <div key={layout} className={`sessions-body is-${layout}`}>{body}</div>
        <SessionsBatchBar batch={batch} labels={labels} />
        {menu.node}
      </section>
    ),
    forget: all.forget,
  };
}

function SessionsSkeleton({ layout, columns }: { layout: SessionsLayout; columns: number }) {
  if (layout === "board") {
    return (
      <div className="sessions-board" aria-hidden="true">
        {Array.from({ length: columns }, (_, column) => (
          <div key={column} className="sessions-col">
            <div className="sessions-col-head"><span className="sessions-skel is-label" /></div>
            <div className="sessions-col-body">
              {Array.from({ length: SKELETON_CARDS }, (_, card) => <div key={card} className="sessions-skel is-card" />)}
            </div>
          </div>
        ))}
      </div>
    );
  }
  return (
    <div className="sessions-list" aria-hidden="true">
      {Array.from({ length: SKELETON_ROWS }, (_, row) => <div key={row} className="sessions-skel is-row" />)}
    </div>
  );
}
