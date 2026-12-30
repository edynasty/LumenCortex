/* All Sessions as a list (module-2-agents DESIGN §3.4, §3.8). The header and rows share one scrollport. */
import type { KeyboardEvent } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Icon } from "../primitives/Icon";
import type { SessionsSort } from "./sessions-model";
import type { SessionRowView } from "./session-row-view";
import { PhaseMark } from "./PhaseMark";
import { SelectionBox } from "./SessionsBatchBar";
import type { SessionsBatch } from "./useSessionsBatch";
import { menuBelow, menuTriggers } from "./useSessionMenu";

type At = { x: number; y: number };

type Props = {
  rows: SessionRowView[];
  sort: SessionsSort;
  labels: AppCopy;
  /** The session whose menu is open. */
  menuId: string;
  batch: SessionsBatch;
  onOpen: (row: SessionRowView) => void;
  onMenu: (row: SessionRowView, at: At) => void;
  onSort: (sort: SessionsSort) => void;
};

/** Arrow keys walk the rows (Home / End to the ends); the row in focus opens on Enter like any button. */
export function moveRowFocus(event: KeyboardEvent<HTMLElement>, selector: string) {
  const keys = ["ArrowDown", "ArrowUp", "Home", "End"];
  if (!keys.includes(event.key)) return;
  const items = [...event.currentTarget.querySelectorAll<HTMLElement>(selector)];
  const at = items.indexOf(document.activeElement as HTMLElement);
  if (at < 0) return;
  event.preventDefault();
  const next = event.key === "Home" ? 0 : event.key === "End" ? items.length - 1 : at + (event.key === "ArrowDown" ? 1 : -1);
  items[Math.max(0, Math.min(items.length - 1, next))]?.focus();
}

export function SessionsList({ rows, sort, labels, menuId, batch, onOpen, onMenu, onSort }: Props) {
  // Newest first is descending; titles run A to Z.
  const sorted = (column: SessionsSort) => (sort === column ? <Icon name={column === "title" ? "moveUp" : "moveDown"} size={11} /> : null);
  // The column buttons and page bar (which also offers Created) share a single sort state.
  const header = (column: SessionsSort, label: string, className: string) => (
    <button type="button" aria-pressed={sort === column} className={`${className} sessions-head-sort ${sort === column ? "is-sorted" : ""}`} onClick={() => onSort(column)}>
      {label}{sorted(column)}
    </button>
  );
  // ⇧↑ / ⇧↓ extend the selection as the focus moves (Finder); the plain arrows only move it.
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    batch.onKeyDown(event);
    if (event.defaultPrevented) return;
    if (event.shiftKey && !event.metaKey && !event.altKey && !event.ctrlKey && (event.key === "ArrowDown" || event.key === "ArrowUp")) {
      const items = [...event.currentTarget.querySelectorAll<HTMLElement>(".sessions-row")];
      const at = items.indexOf(document.activeElement as HTMLElement);
      if (at < 0) return;
      event.preventDefault();
      const next = Math.max(0, Math.min(items.length - 1, at + (event.key === "ArrowDown" ? 1 : -1)));
      items[next].focus();
      batch.extend(rows[at].id, rows[next].id);
      return;
    }
    moveRowFocus(event, ".sessions-row");
  };
  // The list takes the focus of a press that lands on nothing focusable in it: WKWebView focuses a button
  // or a checkbox on a click only when it has an explicit tabindex, and otherwise leaves the focus on the
  // body, where ⌘A is the Edit menu's Select All and Esc does nothing (DESIGN §3.8). -1: never a Tab stop.
  return (
    <div className={`sessions-list ${batch.count > 0 ? "is-selecting" : ""}`} tabIndex={-1} onKeyDown={onKeyDown}>
      <div className="sessions-head">
        <label className="sessions-cell-check">
          <SelectionBox state={batch.state} label={labels.sessionsSelectAll} onChange={batch.toggleAll} />
        </label>
        <span className="sessions-cell-status">{labels.sessionsColStatus}</span>
        {header("title", labels.sessionsColTitle, "sessions-cell-title")}
        <span className="sessions-cell-agent">{labels.sessionsColAgent}</span>
        <span className="sessions-cell-model">{labels.sessionsColModel}</span>
        <span className="sessions-cell-runtime">{labels.sessionsColRuntime}</span>
        {header("updated", labels.sessionsColUpdated, "sessions-cell-time")}
      </div>
      <ul className="sessions-rows" aria-label={labels.allSessions}>
        {rows.map((row) => (
          <li key={row.id} className={`sessions-row-wrap ${menuId === row.id ? "is-menu-open" : ""} ${batch.selected.has(row.id) ? "is-selected" : ""}`}>
            <button
              type="button"
              className="sessions-row"
              data-phase={row.phase}
              data-session-id={row.id}
              aria-label={[row.title, row.status, row.situation, row.parent].filter(Boolean).join(" · ")}
              aria-keyshortcuts="Shift+F10"
              title={row.title}
              onClick={(event) => {
                // ⇧ adds the range from the anchor, ⌘ flips the row (Finder, Mail); a plain click opens.
                if (event.shiftKey) batch.range(row.id);
                else if (event.metaKey || event.ctrlKey) batch.toggle(row.id);
                else onOpen(row);
              }}
              {...menuTriggers((at) => onMenu(row, at))}
            >
              <span className="sessions-cell-status" title={row.status}>
                <PhaseMark phase={row.phase} />
                <span className={`sessions-status ${row.hint}`}>{row.status}</span>
              </span>
              <span className="sessions-cell-title">
                <span className="sessions-title-copy">
                  <span className="sessions-title">{row.title}</span>
                  {(row.parent || row.situation) && (
                    <span className="sessions-situation" title={[row.parent, row.situation].filter(Boolean).join(" · ")}>
                      {row.parent}{row.parent && row.situation && " · "}{row.situation}
                    </span>
                  )}
                </span>
                {row.children && <span className="sessions-children"><Icon name="subagent" size={11} />{row.children}</span>}
              </span>
              <span className="sessions-cell-agent" title={row.agent}>{row.agent}</span>
              <span className="sessions-cell-model mono" title={row.model}>{row.model}</span>
              <span className="sessions-cell-runtime" title={row.runtime.label}>
                <Icon name={row.runtime.kind === "unknown" ? "unknown" : row.runtime.kind} size={11} />
                <span>{row.runtime.label}</span>
              </span>
              <span className="sessions-cell-time" title={row.time}>{row.time}</span>
            </button>
            {/* A sibling of the row, not inside it: controls do not nest. Its cell is the row's first 32px. */}
            <label className="sessions-cell-check sessions-row-check">
              <SelectionBox
                state={batch.selected.has(row.id) ? "all" : "none"}
                label={labels.sessionsSelectRow(row.title)}
                tabIndex={-1}
                onChange={(event) => {
                  if ((event as MouseEvent).shiftKey) batch.range(row.id);
                  else batch.toggle(row.id);
                }}
              />
            </label>
            {/* Out of the Tab order: on the keyboard the row's ⇧F10 opens the same menu. */}
            <button
              type="button"
              tabIndex={-1}
              className="icon-btn is-sm sessions-row-menu"
              aria-label={labels.threadMenu}
              title={labels.threadMenu}
              aria-haspopup="menu"
              aria-expanded={menuId === row.id}
              onClick={(event) => {
                const rowButton = event.currentTarget.parentElement?.querySelector<HTMLElement>(".sessions-row");
                rowButton?.focus();
                onMenu(row, menuBelow(event.currentTarget, 4));
              }}
            >
              <Icon name="more" size={14} />
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}
