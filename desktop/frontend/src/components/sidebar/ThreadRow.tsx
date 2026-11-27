/* Thread row: title + time on line one, durable status + where it runs on line two. */
import type { Session, SessionRuntime } from "../../types";
import { LumenIndicator } from "../primitives/LumenIndicator";
import { Icon } from "../primitives/Icon";
import { PHASE_GLYPH, sessionPhase } from "../../lib/session-phase";
import { menuBelow, menuTriggers } from "../sessions/useSessionMenu";

type Props = {
  session: Session;
  runtime: SessionRuntime;
  title: string;
  active: boolean;
  selected: boolean;
  statusLabel: string;
  attentionTone?: "warning" | "danger";
  /** "In <parent>" for a child session listed because it needs you. */
  parent?: string;
  /** Relative update time, formatted by the caller for the current locale. */
  time: string;
  menuLabel: string;
  /** The sidebar's session menu is open for this row. */
  menuOpen: boolean;
  onSelect: () => void;
  /** Opens the session menu (useSessionMenu, hosted by the sidebar) at a point. */
  onMenu: (at: { x: number; y: number }) => void;
};

export function ThreadRow({
  session,
  runtime,
  title,
  active,
  selected,
  statusLabel,
  attentionTone,
  parent,
  time,
  menuLabel,
  menuOpen,
  onSelect,
  onMenu,
}: Props) {
  const glyph = PHASE_GLYPH[sessionPhase(session.status, active)];
  const statusTone = active ? "hint-running" : attentionTone === "warning" ? "hint-gate" : attentionTone === "danger" ? "hint-failed" : "is-quiet";

  return (
    <div className={`thread-row-wrap ${menuOpen ? "is-menu-open" : ""}`}>
      <button
        type="button"
        className={`thread-row ${selected ? "is-selected" : ""}`}
        aria-current={selected ? "page" : undefined}
        aria-label={[title, statusLabel, parent].filter(Boolean).join(" · ")}
        aria-keyshortcuts="Shift+F10"
        title={title}
        onClick={onSelect}
        {...menuTriggers(onMenu)}
      >
        <span className="thread-row-glyph">
          {active ? <LumenIndicator size={14} /> : <Icon name={glyph.icon} size={14} className={`status-glyph ${glyph.tone}`} />}
        </span>
        <span className="thread-row-title">{title}</span>
        <span className="thread-row-time">{time}</span>
        <span className="thread-row-meta">
          <span className={`thread-row-status ${statusTone}`}>{statusLabel}</span>
          {parent && <span className="thread-row-parent">{parent}</span>}
          {runtime.kind === "worktree" && (
            <span className="thread-row-runtime"><Icon name="worktree" size={11} /><span>{runtime.branch || runtime.path}</span></span>
          )}
        </span>
      </button>

      <button
        type="button"
        className="icon-btn is-sm thread-row-menu"
        aria-label={menuLabel}
        title={menuLabel}
        aria-haspopup="menu"
        aria-expanded={menuOpen}
        onClick={(event) => {
          event.currentTarget.focus();
          onMenu(menuBelow(event.currentTarget, 4));
        }}
      >
        <Icon name="more" size={14} />
      </button>
    </div>
  );
}
