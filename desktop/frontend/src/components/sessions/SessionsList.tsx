/* All Sessions as a list (module-2-agents DESIGN §3.4): one 36px row per session, whole row opens it. */
import type { KeyboardEvent } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { PHASE_GLYPH } from "../../lib/session-phase";
import { Icon } from "../primitives/Icon";
import { LumenIndicator } from "../primitives/LumenIndicator";
import type { SessionsSort } from "./sessions-model";
import type { SessionRowView } from "./session-row-view";

type Props = {
  rows: SessionRowView[];
  sort: SessionsSort;
  labels: AppCopy;
  onOpen: (row: SessionRowView) => void;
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

export function StatusMark({ row }: { row: SessionRowView }) {
  if (row.phase === "running") return <LumenIndicator size={14} />;
  const glyph = PHASE_GLYPH[row.phase];
  return <Icon name={glyph.icon} size={14} className={`status-glyph ${glyph.tone}`} />;
}

export function SessionsList({ rows, sort, labels, onOpen }: Props) {
  // Newest first is descending; titles run A to Z.
  const sorted = (column: SessionsSort) => (sort === column ? <Icon name={column === "title" ? "moveUp" : "moveDown"} size={11} /> : null);
  return (
    <div className="sessions-list">
      <div className="sessions-head" aria-hidden="true">
        <span className="sessions-cell-status">{labels.sessionsColStatus}</span>
        <span className="sessions-cell-title">{labels.sessionsColTitle}{sorted("title")}</span>
        <span className="sessions-cell-agent">{labels.sessionsColAgent}</span>
        <span className="sessions-cell-model">{labels.sessionsColModel}</span>
        <span className="sessions-cell-runtime">{labels.sessionsColRuntime}</span>
        <span className="sessions-cell-time">{labels.sessionsColUpdated}{sorted("updated")}</span>
      </div>
      <ul className="sessions-rows" aria-label={labels.allSessions} onKeyDown={(event) => moveRowFocus(event, ".sessions-row")}>
        {rows.map((row) => (
          <li key={row.id}>
            <button
              type="button"
              className="sessions-row"
              data-phase={row.phase}
              aria-label={[row.title, row.status, row.situation, row.parent].filter(Boolean).join(" · ")}
              title={row.title}
              onClick={() => onOpen(row)}
            >
              <span className="sessions-cell-status">
                <StatusMark row={row} />
                <span className={`sessions-status ${row.hint}`}>{row.status}</span>
              </span>
              <span className="sessions-cell-title">
                <span className="sessions-title">{row.title}</span>
                {row.parent && <span className="sessions-parent">{row.parent}</span>}
                {row.situation && <span className="sessions-situation">{row.situation}</span>}
                {row.children && <span className="sessions-children"><Icon name="subagent" size={11} />{row.children}</span>}
              </span>
              <span className="sessions-cell-agent">{row.agent}</span>
              <span className="sessions-cell-model mono">{row.model}</span>
              <span className="sessions-cell-runtime">
                <Icon name={row.runtime.kind === "worktree" ? "worktree" : "local"} size={11} />
                <span>{row.runtime.label}</span>
              </span>
              <span className="sessions-cell-time">{row.time}</span>
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}
