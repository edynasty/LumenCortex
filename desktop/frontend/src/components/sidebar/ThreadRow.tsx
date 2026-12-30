/*
 * A thread in the sidebar: its title, and one thing at the end of the line - what it needs, that it runs,
 * that it has a new result, or else how long ago it moved. A running thread has a second line that says
 * what it is doing.
 */
import { useContext } from "react";
import { HarnessRegistryContext, harnessName, isExternal } from "../../app/hooks/useHarness";
import type { Locale } from "../../lib/i18n/app-copy";
import type { ListedThread } from "../../lib/projects";
import { Icon } from "../primitives/Icon";
import { PhaseMark } from "../sessions/PhaseMark";
import { menuBelow, menuTriggers } from "../sessions/useSessionMenu";
import { age, sidebarCopy, threadNote } from "./sidebar-copy";

type Props = {
  thread: ListedThread;
  current: boolean;
  /** Its project, where the list does not say it already. */
  project?: string;
  statusLabel: string;
  menuLabel: string;
  menuOpen: boolean;
  now: number;
  locale: Locale;
  onOpen: () => void;
  onMenu: (at: { x: number; y: number }) => void;
};

export function ThreadRow({ thread, current, project, statusLabel, menuLabel, menuOpen, now, locale, onOpen, onMenu }: Props) {
  const { session, title, phase, unseen } = thread;
  const note = threadNote(thread, locale);
  const quiet = phase === "completed" || phase === "created" || phase === "unknown";
  const said = quiet && unseen ? sidebarCopy[locale].unseen : statusLabel;
  const registry = useContext(HarnessRegistryContext);
  const engine = isExternal(session) ? harnessName(session.harness!, registry) : "";
  return (
    <div className={`side-wrap ${menuOpen ? "is-held" : ""}`}>
      <button
        type="button"
        className={`side-row is-thread ${current ? "is-current" : ""} ${unseen ? "is-unseen" : ""}`}
        data-mark-key={`${thread.path}/${session.id}`}
        aria-current={current ? "page" : undefined}
        aria-label={[title, project, said, note, engine].filter(Boolean).join(" · ")}
        aria-keyshortcuts="Shift+F10"
        title={[title, [said, engine].filter(Boolean).join(" · ")].join("\n")}
        onClick={onOpen}
        {...menuTriggers(onMenu)}
      >
        <span className="side-text">
          <span className="side-title">{title}{project && <span className="side-note">{project}</span>}</span>
          {note && <span key={note} className={`side-doing ${phase === "gate" ? "is-gate" : ""}`}>{note}</span>}
        </span>
        <span className="side-tail">
          {!quiet ? <PhaseMark phase={phase} size={13} />
            : unseen ? <span className="side-dot" />
              : <span className="side-age">{age(session.updatedAt, now, locale)}</span>}
        </span>
      </button>
      <span className="side-actions">
        <button
          type="button"
          className="side-action"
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
      </span>
    </div>
  );
}
