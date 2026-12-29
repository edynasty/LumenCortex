/*
 * A project in the sidebar: its name folds and unfolds its threads, "+" starts a new one in it. Folded,
 * the name carries the most urgent thing about them. It is dragged to its place in the list by its name.
 */
import { useId, useState, type DragEvent, type ReactNode } from "react";
import type { Locale } from "../../lib/i18n/app-copy";
import { projectMark, shortList, standsOut, type ListedProject, type ListedThread } from "../../lib/projects";
import { Fold } from "../primitives/Fold";
import { Icon } from "../primitives/Icon";
import { PhaseMark } from "../sessions/PhaseMark";
import { menuBelow, menuTriggers } from "../sessions/useSessionMenu";
import { sidebarCopy } from "./sidebar-copy";

/** How many threads a project shows before "Show more". */
const SHORT = 6;
const DRAG_TYPE = "application/x-lcx-project";

type Props = {
  project: ListedProject;
  unfolded: boolean;
  /** Every thread is shown: the list is filtered. */
  all: boolean;
  /** The thread in front, "" when it is not this project's. */
  current: string;
  locale: Locale;
  row: (thread: ListedThread) => ReactNode;
  onFold: (unfolded: boolean) => void;
  onNew: () => void;
  onRetry: () => void;
  onMenu: (at: { x: number; y: number }) => void;
  menuOpen: boolean;
  /** Puts the dragged project before this one, or after it. */
  onDrop: (path: string, after: boolean) => void;
};

export function ProjectSection({ project, unfolded, all, current, locale, row, onFold, onNew, onRetry, onMenu, menuOpen, onDrop }: Props) {
  const copy = sidebarCopy[locale];
  const [long, setLong] = useState(false);
  const [drop, setDrop] = useState<"before" | "after" | null>(null);
  const id = useId();
  const { name, within, threads } = project;
  const open = unfolded && !project.missing;
  const { shown, hidden } = shortList(threads, all || long ? Infinity : SHORT, (thread) => standsOut(thread) || thread.session.id === current);
  const mark = open ? undefined : projectMark(threads);
  const menuKeys = menuTriggers(onMenu);

  const place = (event: DragEvent<HTMLElement>) => {
    const box = event.currentTarget.getBoundingClientRect();
    return event.clientY > box.top + box.height / 2 ? "after" as const : "before" as const;
  };
  return (
    <section
      className="side-project"
      aria-label={name}
      data-drop={drop ?? undefined}
      onDragOver={(event) => {
        if (!event.dataTransfer.types.includes(DRAG_TYPE)) return;
        event.preventDefault();
        setDrop(place(event));
      }}
      onDragLeave={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDrop(null);
      }}
      onDrop={(event) => {
        setDrop(null);
        const path = event.dataTransfer.getData(DRAG_TYPE);
        if (!path) return;
        event.preventDefault();
        onDrop(path, place(event) === "after");
      }}
    >
      <div
        className={`side-wrap ${menuOpen ? "is-held" : ""}`}
        draggable={!all}
        onDragStart={(event) => {
          event.dataTransfer.setData(DRAG_TYPE, project.path);
          event.dataTransfer.effectAllowed = "move";
        }}
      >
        <button
          type="button"
          className={`side-row is-project ${!open && current ? "is-current" : ""} ${project.missing ? "is-missing" : ""}`}
          data-mark-key={project.path}
          aria-expanded={open}
          aria-controls={open ? id : undefined}
          aria-label={[name, within, project.missing ? copy.missing : mark && copy.marks[mark]].filter(Boolean).join(" · ")}
          title={project.missing ? `${copy.missing}\n${project.path}` : project.path}
          onClick={() => { if (!project.missing) onFold(!unfolded); }}
          onContextMenu={menuKeys.onContextMenu}
          onKeyDown={(event) => {
            if (event.key !== (open ? "ArrowLeft" : "ArrowRight") || project.missing) {
              menuKeys.onKeyDown(event);
              return;
            }
            event.preventDefault();
            onFold(!open);
          }}
        >
          <span className="side-lead"><Icon name={open ? "folderOpen" : "folder"} size={15} /></span>
          <span className="side-title">{name}{within && <span className="side-note">{within}</span>}</span>
          <span className="side-tail">
            {mark === "unseen" ? <span className="side-dot" /> : mark && <PhaseMark phase={mark} size={13} />}
          </span>
        </button>
        <span className="side-actions">
          <button
            type="button"
            className="side-action"
            aria-label={copy.projectMenu(name)}
            title={copy.projectMenu(name)}
            aria-haspopup="menu"
            aria-expanded={menuOpen}
            onClick={(event) => {
              event.currentTarget.focus();
              onMenu(menuBelow(event.currentTarget, 4));
            }}
          >
            <Icon name="more" size={14} />
          </button>
          {!project.missing && (
            <button type="button" className="side-action" aria-label={copy.newIn(name)} title={copy.newIn(name)} onClick={onNew}>
              <Icon name="newThread" size={14} />
            </button>
          )}
        </span>
      </div>
      <Fold open={open} id={id}>
        <div className="side-threads">
          {shown.map(row)}
          {project.error ? (
            <button type="button" className="side-row is-quiet" title={project.error} onClick={onRetry}>
              <span className="side-title">{copy.unreadable}</span><span className="side-tail"><Icon name="retry" size={13} /></span>
            </button>
          ) : project.loaded && threads.length + project.pinned.length === 0 && !all && (
            <button type="button" className="side-row is-quiet" onClick={onNew}><span className="side-title">{copy.noThreads}</span></button>
          )}
          {!all && (hidden > 0 || (long && threads.length > SHORT)) && (
            <button type="button" className="side-row is-quiet" onClick={() => setLong(!long)}>
              <span className="side-title">{hidden > 0 ? copy.more(hidden) : copy.fewer}</span>
            </button>
          )}
        </div>
      </Fold>
    </section>
  );
}
