import { useLayoutEffect, useRef, type KeyboardEvent } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Icon } from "../primitives/Icon";
import { LumenIndicator } from "../primitives/LumenIndicator";
import { clockTime, describeRow, groupHeader } from "./timeline-copy";
import type { TimelineGroup, TimelineRow } from "./timeline-model";

type Props = {
  groups: TimelineGroup[];
  selected: string;
  labels: AppCopy;
  /** The list's accessible name: whose events these are. */
  label: string;
  /** The keyboard moved to a row. */
  onSelect: (row: TimelineRow) => void;
  /** A click or Enter on a row: selects it, and the narrow layout opens its detail panel. */
  onOpen: (row: TimelineRow) => void;
};

/** A row's DOM id, for the listbox's active descendant. */
function rowId(key: string): string {
  return `tl-row-${key.replace(/[^\w-]/g, "_")}`;
}

/**
 * The event list (module-2-agents DESIGN §14.4): rows grouped by run under sticky headers, one listbox
 * the keyboard moves through. New rows keep a list scrolled to its end at the end and leave a list the
 * person scrolled up where it is.
 */
export function TimelineList({ groups, selected, labels, label, onSelect, onOpen }: Props) {
  const scroller = useRef<HTMLDivElement>(null);
  const atEnd = useRef(true);
  const rows = groups.flatMap((group) => group.rows);
  const last = rows.at(-1)?.key;

  useLayoutEffect(() => {
    const element = scroller.current;
    if (element && atEnd.current) element.scrollTop = element.scrollHeight;
  }, [last, rows.length]);

  useLayoutEffect(() => {
    if (!selected) return;
    document.getElementById(rowId(selected))?.scrollIntoView({ block: "nearest" });
  }, [selected]);

  const move = (event: KeyboardEvent) => {
    if (!rows.length) return;
    const index = rows.findIndex((row) => row.key === selected);
    let next = -1;
    if (event.key === "ArrowDown") next = index < 0 ? 0 : Math.min(rows.length - 1, index + 1);
    else if (event.key === "ArrowUp") next = index < 0 ? rows.length - 1 : Math.max(0, index - 1);
    else if (event.key === "Home") next = 0;
    else if (event.key === "End") next = rows.length - 1;
    else if (event.key === "Enter" && index >= 0) {
      event.preventDefault();
      onOpen(rows[index]);
      return;
    }
    if (next < 0) return;
    event.preventDefault();
    onSelect(rows[next]);
  };

  return (
    <div
      ref={scroller}
      className="tl-scroll"
      onScroll={(event) => {
        const element = event.currentTarget;
        atEnd.current = element.scrollHeight - element.scrollTop - element.clientHeight < 8;
      }}
    >
      <div
        className="tl-list"
        role="listbox"
        tabIndex={0}
        aria-label={label}
        aria-activedescendant={selected ? rowId(selected) : undefined}
        onKeyDown={move}
      >
        {groups.map((group, index) => {
          const header = groupHeader(group, labels);
          const headerId = `tl-group-${index}`;
          return (
            <div key={`${group.runId}:${group.rows[0]?.key}`} role="group" aria-labelledby={headerId} className="tl-group">
              <div id={headerId} className="tl-group-head">
                <span className="tl-group-title">{header.title}</span>
                {/* The gap is CSS; the group's name (aria-labelledby) needs it in the text. */}
                {header.state && <span className="sr-only"> · </span>}
                {header.state && <span className={`tl-group-state${header.tone ? ` is-${header.tone}` : ""}`}>{header.state}</span>}
              </div>
              {group.rows.map((row) => {
                const words = describeRow(row, labels);
                const full = [words.title, words.detail, words.end].filter(Boolean).join(" · ");
                return (
                  <div
                    key={row.key}
                    id={rowId(row.key)}
                    role="option"
                    aria-selected={row.key === selected}
                    className={`tl-row${row.key === selected ? " is-selected" : ""}${words.tone ? ` is-${words.tone}` : ""}`}
                    title={full}
                    onClick={() => onOpen(row)}
                  >
                    <time className="tl-time" dateTime={(row.start ?? row.event).at}>{clockTime((row.start ?? row.event).at)}</time>
                    <span className="tl-icon" aria-hidden>
                      {row.outcome === "running" ? <LumenIndicator size={13} /> : <Icon name={words.icon} size={13} />}
                    </span>
                    <span className="tl-title">{words.title}</span>
                    <span className="tl-row-detail">{words.detail}</span>
                    {words.end && <span className="tl-end">{words.end}</span>}
                  </div>
                );
              })}
            </div>
          );
        })}
      </div>
    </div>
  );
}
