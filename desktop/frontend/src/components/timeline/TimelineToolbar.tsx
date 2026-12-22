import { useRef } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { HubAgent } from "../../lib/hub-types";
import { DesktopSelect } from "../primitives/Select";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { agentName, treeRows } from "./TimelineAgents";
import { fill } from "../../lib/i18n/fill";
import { hubState } from "./timeline-copy";
import { TIMELINE_FILTERS, type TimelineFilter } from "./timeline-model";

export type TimelineLayout = "wide" | "medium" | "narrow";

type Props = {
  layout: TimelineLayout;
  labels: AppCopy;
  query: string;
  filter: TimelineFilter;
  shown: number;
  total: number;
  live: boolean;
  /** The agent tree for the medium and narrow layouts' Agent menu. */
  agents: HubAgent[];
  agent: string;
  onQuery: (value: string) => void;
  /** Hands the query to Core: Enter, the clear button, Escape. */
  onSearch: (value: string) => void;
  onFilter: (value: TimelineFilter) => void;
  onLive: (value: boolean) => void;
  onRefresh: () => void;
  onAgent: (sessionId: string) => void;
};

function filterLabel(filter: TimelineFilter, labels: AppCopy): string {
  switch (filter) {
    case "all": return labels.tlFilterAll;
    case "model": return labels.tlFilterModel;
    case "tools": return labels.tlFilterTools;
    case "agents": return labels.tlFilterAgents;
    case "problems": return labels.tlFilterProblems;
  }
}

/**
 * The Timeline view's toolbar (module-2-agents DESIGN §14.3): search handed to Core, the category of
 * the window shown, the count with its denominator, the live switch and a reload. Below the wide
 * layout the agent tree becomes a menu at its start.
 */
export function TimelineToolbar(props: Props) {
  const { layout, labels, query, filter, shown, total, live, agents, agent } = props;
  const composing = useRef(false);
  const filters = TIMELINE_FILTERS.map((value) => ({ value, title: filterLabel(value, labels), label: filterLabel(value, labels) }));
  return (
    <div className="tl-toolbar" role="toolbar" aria-label={labels.tlToolbar}>
      {layout !== "wide" && agents.length > 0 && (
        <DesktopSelect
          className="tl-agent-menu"
          ariaLabel={labels.hubAgents}
          value={agent}
          placeholder={labels.hubAgents}
          onChange={props.onAgent}
          options={treeRows(agents).map(({ agent: row, depth }) => ({
            value: row.sessionId,
            label: `${"\u2002".repeat(depth)}${agentName(row, row.sessionId)}`,
            description: hubState(row.state, labels).word,
          }))}
        />
      )}
      <label className="search-field tl-search" role="search">
        <Icon name="search" size={13} />
        <input
          type="text"
          aria-label={labels.tlSearch}
          placeholder={labels.tlSearch}
          autoComplete="off"
          spellCheck={false}
          value={query}
          onChange={(event) => props.onQuery(event.target.value)}
          onCompositionStart={() => { composing.current = true; }}
          onCompositionEnd={() => { composing.current = false; }}
          onKeyDown={(event) => {
            if (event.nativeEvent.isComposing || composing.current) return;
            if (event.key === "Enter") {
              event.preventDefault();
              props.onSearch(query.trim());
            } else if (event.key === "Escape" && query !== "") {
              event.preventDefault();
              event.stopPropagation();
              props.onQuery("");
              props.onSearch("");
            }
          }}
        />
        {query !== "" && (
          <button type="button" className="tl-search-clear" aria-label={labels.clearFilter} onClick={() => { props.onQuery(""); props.onSearch(""); }}>
            <Icon name="close" size={12} />
          </button>
        )}
      </label>
      {layout === "narrow" ? (
        <DesktopSelect className="tl-filter-menu" ariaLabel={labels.tlFilters} value={filter} placeholder={labels.tlFilters} options={filters} onChange={(value) => props.onFilter(value as TimelineFilter)} />
      ) : (
        <SegmentedControl<TimelineFilter> size="sm" ariaLabel={labels.tlFilters} value={filter} options={filters} onChange={props.onFilter} />
      )}
      <span className="tl-toolbar-end">
        <span className="tl-count" aria-live="polite">
          {!live && <span className="tl-frozen">{labels.tlFrozen}</span>}
          {filter === "all" ? fill(labels.tlCount, { n: total }) : fill(labels.tlCountFiltered, { shown, n: total })}
        </span>
        <IconButton size="sm" label={labels.tlLive} active={live} icon={<Icon name={live ? "run" : "paused"} size={13} />} onClick={() => props.onLive(!live)} />
        <IconButton size="sm" label={labels.runtimeRefresh} icon={<Icon name="refresh" size={13} />} onClick={props.onRefresh} />
      </span>
    </div>
  );
}
