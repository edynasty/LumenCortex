/*
 * The All Sessions page's controller (module-2-agents DESIGN §3): the folder sidebar and the main area
 * for route.kind === "sessions". It stays mounted while other pages are in front, so the search text
 * and the sort survive a visit to a thread; the folder and the layout are the tab's position.
 */
import { useDeferredValue, useEffect, useMemo, useState, type ReactNode } from "react";
import { agentName } from "../../app/agent-catalog";
import type { WorkspaceRoute } from "../../app/workspace-route";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { phaseFolder } from "../../lib/session-phase";
import { useNow } from "../../lib/use-now";
import type { AgentEntry, Session } from "../../types";
import { Button } from "../primitives/Button";
import { EmptyState } from "../primitives/EmptyState";
import { Icon } from "../primitives/Icon";
import { SessionsBoard, type BoardColumn } from "./SessionsBoard";
import { folderTitle, SessionsFolders } from "./SessionsFolders";
import { SessionsList } from "./SessionsList";
import { SessionsPageBar } from "./SessionsPageBar";
import { boardColumns, folderCounts, sessionEntries, visibleEntries, type SessionsFolder, type SessionsLayout, type SessionsSort } from "./sessions-model";
import { sessionRowView, type SessionRowView } from "./session-row-view";
import { SESSIONS_MAX, useAllSessions } from "./useAllSessions";
import "./sessions.css";

type Input = {
  route: WorkspaceRoute;
  workspace: string;
  /** The app's live window of sessions. */
  sessions: Session[];
  activeRunIds: ReadonlySet<string>;
  agents: readonly AgentEntry[];
  labels: AppCopy;
  locale: Locale;
  onSetRoute: (route: WorkspaceRoute) => void;
  onOpenThread: (sessionId: string) => void;
  onNewTask: () => void;
};

const SKELETON_ROWS = 6;
const SKELETON_CARDS = 3;

export function useSessionsPage(input: Input): { sidebar: ReactNode; content: ReactNode } {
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

  const all = useAllSessions({ enabled, workspace, live: input.sessions });
  const now = useNow(30_000);
  const entries = useMemo(() => sessionEntries(all.sessions, input.activeRunIds), [all.sessions, input.activeRunIds]);
  const counts = useMemo(() => folderCounts(entries), [entries]);
  const visible = useMemo(
    () => (enabled ? visibleEntries(entries, folder, deferredQuery, sort, locale) : []),
    [enabled, entries, folder, deferredQuery, sort, locale],
  );
  const rows = useMemo(() => {
    const titles = new Map(entries.map((entry) => [entry.session.id, entry.title]));
    const agents = new Map(input.agents.map((agent) => [agent.id, agentName(agent, labels)]));
    const context = {
      workspace,
      labels,
      locale,
      now,
      titles,
      agentLabel: (id: string | undefined) => (id ? agents.get(id) ?? id : ""),
    };
    return visible.map((entry) => sessionRowView(entry, context));
  }, [visible, entries, input.agents, workspace, labels, locale, now]);

  if (!enabled) return { sidebar: null, content: null };

  const go = (next: { folder?: SessionsFolder; layout?: SessionsLayout }) =>
    onSetRoute({ kind: "sessions", folder: next.folder ?? folder, layout: next.layout ?? layout });
  const open = (row: SessionRowView) => input.onOpenThread(row.id);
  const clearQuery = () => {
    setText("");
    setQuery("");
  };

  const loading = all.status === "loading";
  const summary = loading
    ? labels.filesLoading
    : all.status === "error"
      ? labels.sessionsPartial
      : all.capped
        ? labels.sessionsCapped(SESSIONS_MAX)
        : labels.sessionsCount(rows.length);

  const bar = (
    <SessionsPageBar
      text={text}
      sort={sort}
      layout={layout}
      summary={summary}
      labels={labels}
      onText={(value, composing) => {
        setText(value);
        if (!composing) setQuery(value);
      }}
      onSort={setSort}
      onLayout={(next) => go({ layout: next })}
    />
  );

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
  } else if (rows.length === 0 && (layout === "list" || deferredQuery.trim())) {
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
  } else if (layout === "board") {
    const columns: BoardColumn[] = boardColumns(folder).map((column) => ({
      folder: column,
      title: folderTitle(column, labels),
      rows: rows.filter((row) => phaseFolder(row.phase) === column),
    }));
    body = <SessionsBoard columns={columns} labels={labels} onOpen={open} />;
  } else {
    body = <SessionsList rows={rows} sort={sort} labels={labels} onOpen={open} />;
  }

  return {
    sidebar: (
      <SessionsFolders
        folder={folder}
        counts={loading ? undefined : counts}
        labels={labels}
        onSelect={(next) => go({ folder: next })}
      />
    ),
    content: (
      <section className="sessions-page" aria-label={`${labels.allSessions}: ${folderTitle(folder, labels)}`}>
        {bar}
        {all.status === "error" && (
          <div className="sessions-banner" role="alert">
            <Icon name="failed" size={14} />
            <span>{labels.sessionsLoadError}</span>
            <Button variant="ghost" size="sm" onClick={all.reload}>{labels.retry}</Button>
          </div>
        )}
        {/* Keyed by layout: switching List and Board fades the new view in (DESIGN §9). */}
        <div key={layout} className={`sessions-body is-${layout}`}>{body}</div>
      </section>
    ),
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
