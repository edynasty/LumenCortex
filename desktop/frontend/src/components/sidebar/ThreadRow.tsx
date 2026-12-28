/* Thread row: title + time on line one, durable status + where it runs on line two. */
import type { Session, SessionRuntimeView } from "../../types";
import { PHASE_HINT, sessionPhase } from "../../lib/session-phase";
import { isExternal, harnessName } from "../../app/hooks/useHarness";
import { Icon } from "../primitives/Icon";
import { PhaseMark } from "../sessions/PhaseMark";
import { menuBelow, menuTriggers } from "../sessions/useSessionMenu";

type Props = {
  session: Session;
  runtime: SessionRuntimeView;
  title: string;
  active: boolean;
  selected: boolean;
  statusLabel: string;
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
  parent,
  time,
  menuLabel,
  menuOpen,
  onSelect,
  onMenu,
}: Props) {
  const phase = sessionPhase(session.status, active);
  const executor = isExternal(session) ? harnessName(session.harness!) : "";

  return (
    <div className={`thread-row-wrap ${menuOpen ? "is-menu-open" : ""}`}>
      <button
        type="button"
        className={`thread-row ${selected ? "is-selected" : ""}`}
        aria-current={selected ? "page" : undefined}
        aria-label={[title, statusLabel, executor, parent].filter(Boolean).join(" · ")}
        aria-keyshortcuts="Shift+F10"
        title={title}
        onClick={onSelect}
        {...menuTriggers(onMenu)}
      >
        <span className="thread-row-glyph">
          <PhaseMark phase={phase} />
        </span>
        <span className="thread-row-title">{title}</span>
        <span className="thread-row-time">{time}</span>
        <span className="thread-row-meta">
          <span className={`thread-row-status ${PHASE_HINT[phase]}`}>{statusLabel}</span>
          {executor && <span className="thread-row-parent">{executor}</span>}
          {parent && <span className="thread-row-parent">{parent}</span>}
          {runtime.kind === "worktree" && (
            <span className="thread-row-runtime"><Icon name="worktree" size={11} /><span>{runtime.branch ?? ""}</span></span>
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
