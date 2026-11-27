/*
 * One session in a short list (module-2-agents DESIGN §4): the home page's sections, and the inbox
 * after it (§5). One line of 36px: the status mark, the title, what is going on, the time. The whole
 * row opens the session.
 */
import type { SessionRowView } from "./session-row-view";
import { StatusMark } from "./SessionsList";
import "./brief-row.css";

/** What the row says after the status: the parent of a child that needs you, then where it stands; a running one says where it runs. */
export function briefDetail(row: SessionRowView): string {
  const parts = [row.parent, row.situation].filter(Boolean);
  if (parts.length === 0 && (row.phase === "running" || row.phase === "elsewhere") && row.runtime.kind === "worktree") parts.push(row.runtime.label);
  return parts.join(" · ");
}

export function SessionBriefRow({ row, onOpen }: { row: SessionRowView; onOpen: (sessionId: string) => void }) {
  const detail = briefDetail(row);
  return (
    <li>
      <button
        type="button"
        className="brief-row"
        aria-label={[row.title, row.status, detail].filter(Boolean).join(" · ")}
        title={row.title}
        onClick={() => onOpen(row.id)}
      >
        <span className="brief-row-glyph"><StatusMark row={row} /></span>
        <span className="brief-row-title">{row.title}</span>
        {/* Not nested in a wrapper: the situation's box must be able to give its room to the title. */}
        <span className={`brief-row-status ${row.hint}`}>{row.status}</span>
        {detail && <span className="brief-row-situation">{detail}</span>}
        <span className="brief-row-time">{row.time}</span>
      </button>
    </li>
  );
}
