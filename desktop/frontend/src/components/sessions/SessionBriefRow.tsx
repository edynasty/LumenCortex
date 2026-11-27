/*
 * One session in a short list (module-2-agents DESIGN §4–§5): the home page's sections and the inbox.
 * One line of 36px: the status mark, the title, what is going on, the time. The whole row opens the
 * session; an action of the row (approving a gate) is a second button after it, never inside it, and
 * a row with one puts its detail on a second line, where the button cannot squeeze it out.
 */
import type { ReactNode } from "react";
import type { SessionRowView } from "./session-row-view";
import { PhaseMark } from "./PhaseMark";
import "./brief-row.css";

/** What the row says after the status: the parent of a child that needs you, then where it stands; a running one says where it runs. */
export function briefDetail(row: SessionRowView): string {
  const parts = [row.parent, row.situation].filter(Boolean);
  if (parts.length === 0 && (row.phase === "running" || row.phase === "elsewhere") && row.runtime.kind === "worktree") parts.push(row.runtime.label);
  return parts.join(" · ");
}

type Props = {
  row: SessionRowView;
  onOpen: (sessionId: string) => void;
  /** Replaces the detail after the status (the gate waiting for approval). */
  detail?: string;
  /** A failure shown in place of the detail and announced once. */
  alert?: string;
  /** The row's own action, after the row's button. */
  action?: ReactNode;
  /** The row's work is done and it is about to leave the list: it fades. */
  leaving?: boolean;
};

export function SessionBriefRow({ row, onOpen, detail = briefDetail(row), alert, action, leaving = false }: Props) {
  const shown = alert ?? detail;
  return (
    <li className={`brief-item${action ? " has-action" : ""}${leaving ? " is-leaving" : ""}`}>
      <button
        type="button"
        className="brief-row"
        aria-label={[row.title, row.status, shown].filter(Boolean).join(" · ")}
        title={row.title}
        onClick={() => onOpen(row.id)}
      >
        <span className="brief-row-glyph"><PhaseMark phase={row.phase} /></span>
        <span className="brief-row-title">{row.title}</span>
        {/* Not nested in a wrapper: the situation's box must be able to give its room to the title. */}
        <span className={`brief-row-status ${row.hint}`}>{row.status}</span>
        {shown && <span className={`brief-row-situation${alert ? " is-bad" : ""}`}>{shown}</span>}
        <span className="brief-row-time">{row.time}</span>
      </button>
      {action}
      {alert && <span className="sr-only" role="alert">{alert}</span>}
    </li>
  );
}
