/*
 * All Sessions as a board (module-2-agents DESIGN §3.5): one column per phase folder, cards that open
 * the session. Nothing is dragged: a session changes column only when Core reports a new status.
 */
import { useState, type KeyboardEvent } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { PhaseFolder } from "../../lib/session-phase";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import type { SessionRowView } from "./session-row-view";
import { PhaseMark } from "./PhaseMark";
import { menuBelow, menuTriggers } from "./useSessionMenu";

/** Cards a column draws before "Show more": a column of hundreds stays cheap to lay out. */
export const BOARD_PAGE = 50;

export type BoardColumn = { folder: PhaseFolder; title: string; rows: SessionRowView[] };

type At = { x: number; y: number };

type CardProps = {
  labels: AppCopy;
  /** The session whose menu is open. */
  menuId: string;
  onOpen: (row: SessionRowView) => void;
  onMenu: (row: SessionRowView, at: At) => void;
};

type Props = CardProps & { columns: BoardColumn[] };

/**
 * Up / Down within a column, Left / Right to the nearest card at about the same height in the next
 * column that has one.
 */
function moveCardFocus(event: KeyboardEvent<HTMLElement>) {
  if (!["ArrowDown", "ArrowUp", "ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
  const card = (document.activeElement as HTMLElement | null)?.closest<HTMLElement>(".sessions-card");
  if (!card || !event.currentTarget.contains(card)) return;
  const columns = [...event.currentTarget.querySelectorAll<HTMLElement>(".sessions-col")]
    .map((column) => [...column.querySelectorAll<HTMLElement>(".sessions-card")]);
  const col = columns.findIndex((cards) => cards.includes(card));
  const row = columns[col].indexOf(card);
  event.preventDefault();
  const cards = columns[col];
  if (event.key === "Home" || event.key === "End") {
    cards[event.key === "Home" ? 0 : cards.length - 1].focus();
    return;
  }
  if (columns.length === 1) {
    // A single filtered lane tiles its cards, unlike a lane of the full board.
    const firstTop = cards[0].getBoundingClientRect().top;
    const nextLine = cards.findIndex((item) => item.getBoundingClientRect().top > firstTop);
    const stride = nextLine < 0 ? cards.length : nextLine;
    const step = event.key === "ArrowDown" ? stride : event.key === "ArrowUp" ? -stride : event.key === "ArrowRight" ? 1 : -1;
    cards[row + step]?.focus();
    return;
  }
  if (event.key === "ArrowDown" || event.key === "ArrowUp") {
    cards[row + (event.key === "ArrowDown" ? 1 : -1)]?.focus();
    return;
  }
  const step = event.key === "ArrowRight" ? 1 : -1;
  for (let next = col + step; next >= 0 && next < columns.length; next += step) {
    if (columns[next].length > 0) {
      columns[next][Math.min(row, columns[next].length - 1)].focus();
      return;
    }
  }
}

function Card({ row, labels, menuId, onOpen, onMenu }: CardProps & { row: SessionRowView }) {
  return (
    <div className={`sessions-card-wrap ${menuId === row.id ? "is-menu-open" : ""}`}>
      <button
        type="button"
        className="sessions-card"
        data-phase={row.phase}
        title={row.title}
        aria-label={[row.title, row.status, row.situation, row.parent].filter(Boolean).join(" · ")}
        aria-keyshortcuts="Shift+F10"
        onClick={() => onOpen(row)}
        {...menuTriggers((at) => onMenu(row, at))}
      >
        <span className="sessions-card-top">
          <PhaseMark phase={row.phase} />
          <span className={`sessions-status ${row.hint}`} title={row.status}>{row.status}</span>
          <span className="sessions-card-time" title={row.time}>{row.time}</span>
        </span>
        <span className="sessions-card-title">{row.title}</span>
        {(row.parent || row.situation) && <span className="sessions-card-situation" title={row.parent || row.situation}>{row.parent || row.situation}</span>}
        <span className="sessions-card-meta">
          {row.agent && <span title={row.agent}>{row.agent}</span>}
          {row.model && <span className="sessions-card-model" title={row.model}>{row.model}</span>}
          <span className="sessions-card-runtime" title={row.runtime.label}>
            <Icon name={row.runtime.kind === "unknown" ? "unknown" : row.runtime.kind} size={11} />
            <span>{row.runtime.label}</span>
          </span>
          {row.children && <span className="sessions-children"><Icon name="subagent" size={11} />{row.children}</span>}
        </span>
      </button>
      {/* The header reserves this space; ⇧F10 opens the same menu. */}
      <button
        type="button"
        tabIndex={-1}
        className="icon-btn is-sm sessions-card-menu"
        aria-label={labels.threadMenu}
        title={labels.threadMenu}
        aria-haspopup="menu"
        aria-expanded={menuId === row.id}
        onClick={(event) => {
          (event.currentTarget.previousElementSibling as HTMLElement | null)?.focus();
          onMenu(row, menuBelow(event.currentTarget, 4));
        }}
      >
        <Icon name="more" size={14} />
      </button>
    </div>
  );
}

function Column({ column, ...card }: CardProps & { column: BoardColumn }) {
  const [shown, setShown] = useState(BOARD_PAGE);
  const rest = column.rows.length - shown;
  return (
    <section className={`sessions-col is-${column.folder}`} data-folder={column.folder} aria-label={`${column.title} (${column.rows.length})`}>
      <h3 className="sessions-col-head">
        <span className="sessions-dot" aria-hidden="true" />
        <span>{column.title}</span>
        <span className="section-count">{column.rows.length}</span>
      </h3>
      <div className="sessions-col-body">
        {column.rows.length === 0 && <p className="sessions-col-empty">{card.labels.sessionsColumnEmpty}</p>}
        {column.rows.slice(0, shown).map((row) => <Card key={row.id} row={row} {...card} />)}
        {rest > 0 && (
          <Button variant="ghost" size="sm" className="sessions-col-more" onClick={() => setShown(shown + BOARD_PAGE)}>
            {card.labels.sessionsShowMore(Math.min(rest, BOARD_PAGE))}
          </Button>
        )}
      </div>
    </section>
  );
}

export function SessionsBoard({ columns, ...card }: Props) {
  return (
    <div className="sessions-board" onKeyDown={moveCardFocus}>
      {columns.map((column) => <Column key={column.folder} column={column} {...card} />)}
    </div>
  );
}
