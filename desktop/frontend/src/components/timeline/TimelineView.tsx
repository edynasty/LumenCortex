import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { usePresence } from "../primitives/usePresence";
import { useFocusTrap } from "../primitives/useFocusTrap";
import { AgentDetail } from "./AgentDetail";
import { EventDetail } from "./EventDetail";
import { PlanForm, TaskDetail } from "./TaskDetail";
import { agentName, TimelineAgents, TimelineTaskList } from "./TimelineAgents";
import { TimelineList } from "./TimelineList";
import { TimelineToolbar, type TimelineLayout } from "./TimelineToolbar";
import { fill } from "../../lib/i18n/fill";
import { matchesFilter, timelineGroups, timelineRows, type TimelineFilter, type TimelineRow } from "./timeline-model";
import { useAgentHub } from "./useAgentHub";
import { useTimelineEvents, WINDOW_EVENTS } from "./useTimelineEvents";
import "./timeline.css";

/** What the detail column shows: the current agent, a row of its events, or a task of the root's DAG. */
type Selection = { kind: "agent" } | { kind: "event"; key: string } | { kind: "task"; id: string } | { kind: "plan" };

/** The view's own width (the sidebar and inspector change it), measured before paint. */
function useWidth() {
  const ref = useRef<HTMLElement>(null);
  const [width, setWidth] = useState(1440);
  useLayoutEffect(() => {
    const element = ref.current;
    if (!element) return;
    setWidth(element.getBoundingClientRect().width);
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width));
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  return [ref, width] as const;
}

function layoutFor(width: number): TimelineLayout {
  if (width >= 1080) return "wide";
  return width >= 760 ? "medium" : "narrow";
}

type Props = {
  rootSessionId: string;
  workspace?: string;
  workspaceGeneration?: number;
  labels: AppCopy;
  onOpenSession: (sessionId: string) => void;
};

/**
 * A session tab's Timeline view (module-2-agents DESIGN §14): what happened, run by run, and who is
 * doing it. Events come from Core's durable history as one continuous window; the agents, tasks and
 * every control come from Core's Hub view of this session's tree.
 */
export function TimelineView({ rootSessionId, workspace = "", workspaceGeneration = 0, labels, onOpenSession }: Props) {
  const [ref, width] = useWidth();
  const layout = layoutFor(width);
  const hub = useAgentHub(rootSessionId, labels, workspace, workspaceGeneration);
  const agents = hub.view?.agents ?? [];
  const tasks = hub.view?.tasks ?? [];
  const [chosen, setChosen] = useState(rootSessionId);
  // An agent that left the tree falls back to the root.
  const agentId = !hub.view || agents.some((row) => row.sessionId === chosen) ? chosen : rootSessionId;
  const agent = agents.find((row) => row.sessionId === agentId);
  const [selection, setSelection] = useState<Selection>({ kind: "agent" });
  const [filter, setFilter] = useState<TimelineFilter>("all");
  const [query, setQuery] = useState("");
  const [search, setSearch] = useState("");
  const [overlay, setOverlay] = useState(false);
  const overlayRef = useRef<HTMLDivElement>(null);
  const events = useTimelineEvents(agentId, search, workspace ? workspaceGeneration : undefined);

  const rows = useMemo(() => timelineRows(events.events), [events.events]);
  const shown = useMemo(() => rows.filter((row) => matchesFilter(row, filter)), [rows, filter]);
  const groups = useMemo(() => timelineGroups(shown), [shown]);
  const selectedRow = selection.kind === "event" ? rows.find((row) => row.key === selection.key) : undefined;
  const selectedTask = selection.kind === "task" ? tasks.find((task) => task.id === selection.id) : undefined;

  const narrow = layout === "narrow";
  const presence = usePresence(narrow && overlay);
  // The detail panel covers the list: focus moves in, Escape closes it and focus returns to the row.
  useFocusTrap(overlayRef, narrow && overlay, () => setOverlay(false));
  useEffect(() => { if (!narrow) setOverlay(false); }, [narrow]);

  const chooseAgent = (sessionId: string) => {
    setChosen(sessionId);
    setSelection({ kind: "agent" });
    if (narrow) setOverlay(true);
  };
  const openRow = (row: TimelineRow) => {
    setSelection({ kind: "event", key: row.key });
    if (narrow) setOverlay(true);
  };
  const closeOverlay = () => setOverlay(false);
  const refresh = () => {
    hub.refresh();
    events.reload();
  };

  const taskList = (
    <TimelineTaskList
      tasks={tasks}
      selected={selection.kind === "task" ? selection.id : selection.kind === "plan" ? "plan" : ""}
      labels={labels}
      onSelect={(id) => setSelection({ kind: "task", id })}
      onPlan={() => setSelection({ kind: "plan" })}
    />
  );

  let detail;
  if (selectedRow) {
    detail = <EventDetail key={selectedRow.key} row={selectedRow} labels={labels} />;
  } else if (selectedTask) {
    detail = (
      <TaskDetail
        task={selectedTask}
        agents={agents}
        busy={hub.busy}
        labels={labels}
        onStart={(id) => void hub.startTask(id)}
        onCancelWorker={(id) => void hub.cancelWorker(id)}
        onSelectAgent={chooseAgent}
        stopNotice={hub.stopNotice}
        error={hub.error}
      />
    );
  } else if (selection.kind === "plan" && tasks.length === 0) {
    detail = <PlanForm busy={hub.busy} labels={labels} onConfigure={hub.configure} />;
  } else if (agent) {
    detail = (
      <AgentDetail key={agent.sessionId} agent={agent} hub={hub} root={rootSessionId} labels={labels} onOpenSession={onOpenSession}>
        {layout !== "wide" && agentId === rootSessionId && agents.length > 0 && taskList}
      </AgentDetail>
    );
  } else {
    detail = <p className="tl-placeholder">{hub.error || (hub.view ? labels.hubNoAgents : labels.loading)}</p>;
  }
  const crumb = selection.kind !== "agent" && agent && (
    <button type="button" className="tl-crumb" onClick={() => setSelection({ kind: "agent" })}>
      <Icon name="subagent" size={12} />
      <span>{agentName(agent, agentId)}</span>
    </button>
  );
  const column = (
    <section className="tl-detail" aria-label={labels.tlDetails}>
      {narrow && (
        <div className="tl-detail-bar">
          <Button size="sm" variant="ghost" icon={<Icon name="back" size={13} />} onClick={closeOverlay}>{labels.tlBack}</Button>
          {crumb}
        </div>
      )}
      {!narrow && crumb && <div className="tl-detail-bar">{crumb}</div>}
      <div className="tl-detail-scroll">{detail}</div>
    </section>
  );

  const listLabel = agentId === rootSessionId ? labels.tlEvents : fill(labels.tlEventsOf, { agent: agentName(agent, agentId) });
  return (
    <section ref={ref} className="timeline" data-layout={layout} aria-label={labels.timelineView}>
      <TimelineToolbar
        layout={layout}
        labels={labels}
        query={query}
        filter={filter}
        shown={shown.length}
        total={rows.length}
        live={events.live}
        agents={agents}
        agent={agentId}
        onQuery={setQuery}
        onSearch={setSearch}
        onFilter={setFilter}
        onLive={events.setLive}
        onRefresh={refresh}
        onAgent={chooseAgent}
      />
      <div className="tl-body">
        {layout === "wide" && (
          <TimelineAgents
            agents={agents}
            tasks={tasks}
            agent={agentId}
            task={selection.kind === "task" ? selection.id : selection.kind === "plan" ? "plan" : ""}
            streamLive={hub.streamLive}
            streamEnd={hub.streamEnd}
            streamExhausted={hub.streamExhausted}
            error={hub.error}
            labels={labels}
            onSelectAgent={chooseAgent}
            onSelectTask={(id) => setSelection({ kind: "task", id })}
            onPlan={() => setSelection({ kind: "plan" })}
            onRefresh={hub.refresh}
            onReconnect={hub.reconnectStream}
          />
        )}
        <div className="tl-events">
          {hub.view?.incomplete && <p className="tl-banner" role="status">{labels.hubViewIncomplete}</p>}
          {hub.streamExhausted && !hub.streamLive && (
            <div className="tl-banner" role="status">
              <span>{labels.hubStreamDegraded}</span>
              <Button size="sm" variant="ghost" onClick={hub.reconnectStream}>{labels.hubStreamReconnect}</Button>
            </div>
          )}
          {hub.gap && <p className="tl-banner">{fill(labels.hubStreamGap, { lost: hub.gap.lost })}{hub.resumed ? ` ${labels.hubStreamResumed}` : ""}</p>}
          {hub.eventsLost && <p className="tl-banner" role="status">{labels.hubEventsLost}</p>}
          {events.error && (
            <div className="tl-banner is-bad" role="alert">
              <span>{fill(labels.tlReadFailed, { error: events.error })}</span>
              <Button size="sm" variant="ghost" onClick={events.retry}>{labels.retry}</Button>
            </div>
          )}
          {events.trimmed && <p className="tl-banner">{fill(labels.tlTrimmed, { n: WINDOW_EVENTS })}</p>}
          {events.pruned && !events.trimmed && <p className="tl-banner">{labels.tlPruned}</p>}
          {events.loading && rows.length === 0 ? (
            <div className="tl-skeleton" aria-busy="true" aria-label={labels.loading}>
              {Array.from({ length: 6 }, (_, index) => <span key={index} />)}
            </div>
          ) : rows.length === 0 && !events.error ? (
            <p className="tl-empty">{search ? labels.tlNoMatch : labels.tlEmpty}</p>
          ) : shown.length === 0 ? (
            <p className="tl-empty">{labels.tlNoMatch}</p>
          ) : (
            <TimelineList
              groups={groups}
              selected={selectedRow?.key ?? ""}
              labels={labels}
              label={listLabel}
              onSelect={(row) => setSelection({ kind: "event", key: row.key })}
              onOpen={openRow}
            />
          )}
        </div>
        {!narrow && column}
        {narrow && presence.present && (
          <div ref={overlayRef} className="tl-overlay" data-state={presence.state}>
            {column}
          </div>
        )}
      </div>
    </section>
  );
}
