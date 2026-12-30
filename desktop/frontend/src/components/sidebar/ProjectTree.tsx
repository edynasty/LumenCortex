/*
 * The sidebar's list: the pinned threads of every project, each project with its threads, and the
 * conversations that belong to no project. A thread of any project opens with one click.
 */
import { useDeferredValue, useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { phaseLabel } from "../../app/presentation-model";
import type { Projects } from "../../app/hooks/useProjects";
import type { WorkspaceRoute } from "../../app/workspace-route";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { matchesThread, moveProject, type ListedProject, type ListedThread } from "../../lib/projects";
import { useNow } from "../../lib/use-now";
import { GlideList } from "../primitives/GlideList";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { moveRowFocus } from "../sessions/SessionsList";
import { useSessionMenu } from "../sessions/useSessionMenu";
import { ProjectSection } from "./ProjectSection";
import { sidebarCopy } from "./sidebar-copy";
import { ThreadRow } from "./ThreadRow";
import { useProjectMenu } from "./useProjectMenu";
import { useUnfolded } from "./unfolded";

export type ProjectTreeProps = {
  projects: Projects;
  workspace: string;
  /** The thread in front, "" when another page is. */
  front: string;
  locale: Locale;
  labels: AppCopy;
  onGo: (path: string, route: WorkspaceRoute) => void;
  onPickProject: () => void;
  onRemoveProject: (path: string) => void;
  onImportProject?: (path: string) => void;
  /** Starts the delete confirmation, in the thread's project. */
  onDelete: (thread: ListedThread) => void;
};

export function ProjectTree({ projects, workspace, front, locale, labels, onGo, onPickProject, onRemoveProject, onImportProject, onDelete }: ProjectTreeProps) {
  const copy = sidebarCopy[locale];
  const now = useNow(30_000);
  const [filtering, setFiltering] = useState(false);
  const [text, setText] = useState("");
  const query = useDeferredValue(text.trim().toLowerCase());
  const [unfolded, setUnfolded] = useUnfolded(workspace);

  // What the user chose is marked at once, also while its project is still being opened.
  const { opening, loose } = projects;
  const current = opening ? (opening.route.kind === "thread" ? opening.route.sessionId : "") : front;
  const currentPath = opening?.path ?? workspace;

  const nodes = [...projects.projects, ...(loose ? [loose] : [])];
  // The same source session can be imported in two projects. A menu action must address the
  // listed copy, not whichever project happens to come first or be in front after a switch.
  const find = (key: string) => {
    const [path, id] = key.split("\0");
    const node = nodes.find((project) => project.path === path);
    return node?.pinned.find((thread) => thread.session.id === id) ?? node?.threads.find((thread) => thread.session.id === id);
  };
  const names = new Map(nodes.map((node) => [node.path, node.loose ? copy.loose : node.name]));
  const menu = useSessionMenu(labels, {
    onRename: (id, title) => { const thread = find(id); if (thread) projects.patch(thread, { title }); },
    onPin: (id, pinned) => { const thread = find(id); if (thread) projects.patch(thread, { pinned }); },
    onArchive: (id, archived) => { const thread = find(id); if (thread) projects.patch(thread, { archived }); },
    onDelete: (id) => { const thread = find(id); if (thread) onDelete(thread); },
    onStop: (id) => { const thread = find(id); if (thread) projects.stop(thread); },
  });
  const projectMenu = useProjectMenu({ copy, projects: projects.projects, order: projects.order, onOrder: projects.setOrder, onGo, onRemove: onRemoveProject, onImport: onImportProject });

  const row = (thread: ListedThread, project?: string) => {
    const key = `${thread.path}\0${thread.session.id}`;
    return <ThreadRow
      key={key}
      thread={thread}
      project={project}
      current={thread.path === currentPath && thread.session.id === current}
      statusLabel={phaseLabel(labels, thread.phase, thread.session.status)}
      menuLabel={labels.threadMenu}
      menuOpen={menu.openId === key}
      now={now}
      locale={locale}
      onOpen={() => onGo(thread.path, { kind: "thread", sessionId: thread.session.id })}
      onMenu={(at) => menu.open({
        id: key, title: thread.title, pinned: thread.pinned, archived: false, active: thread.phase === "running",
      }, at)}
    />;
  };
  const filtered = (node: ListedProject): ListedProject => (query
    ? { ...node, threads: [...node.pinned, ...node.threads].filter((thread) => matchesThread(thread, query)), pinned: [] } : node);
  const listed = projects.projects.map(filtered).filter((node) => !query || node.threads.length > 0);
  const looseThreads = loose ? filtered(loose).threads : [];
  const pinned = query ? [] : nodes.flatMap((node) => node.pinned);

  const closeFilter = () => {
    setText("");
    setFiltering(false);
  };
  return (
    <>
      <GlideList
        className="side-list"
        row=".side-row, .side-action"
        current=".side-row.is-current"
        onKeyDown={(event: KeyboardEvent<HTMLDivElement>) => moveRowFocus(event, ".side-row")}
      >
        {pinned.length > 0 && (
          <section className="side-group" aria-label={copy.pinned}>
            <Head title={copy.pinned} />
            {pinned.map((thread) => row(thread, names.get(thread.path)))}
          </section>
        )}
        <section className="side-group" aria-label={copy.projects}>
          <Head title={copy.projects}>
            <HeadAction icon="search" label={copy.filter} pressed={filtering} onClick={() => (filtering ? closeFilter() : setFiltering(true))} />
            <HeadAction icon="addFolder" label={copy.addProject} onClick={onPickProject} />
          </Head>
          {filtering && <Filter text={text} label={copy.filter} onText={setText} onClose={closeFilter} />}
          {listed.map((project) => (
            <ProjectSection
              key={project.path}
              project={project}
              unfolded={query !== "" || unfolded(project.path, projects.order.indexOf(project.path))}
              all={query !== ""}
              current={project.path === currentPath && project.threads.some((thread) => thread.session.id === current) ? current : ""}
              locale={locale}
              row={(thread) => row(thread)}
              onFold={(open) => setUnfolded(project.path, open)}
              onNew={() => onGo(project.path, { kind: "new-task" })}
              onRetry={projects.reload}
              onMenu={(at) => projectMenu.open(project.path, at)}
              menuOpen={projectMenu.openPath === project.path}
              onDrop={(path, after) => {
                const { order } = projects;
                projects.setOrder(moveProject(order, path, after ? order[order.indexOf(project.path) + 1] : project.path));
              }}
            />
          ))}
          {query !== "" && listed.length + looseThreads.length === 0 && <p className="side-empty">{labels.noMatches}</p>}
        </section>
        {loose && (query === "" || looseThreads.length > 0) && (
          <section className="side-group" aria-label={copy.loose}>
            <Head title={copy.loose} hint={copy.looseHint}>
              <HeadAction icon="newThread" label={copy.newLoose} onClick={() => onGo(loose.path, { kind: "new-task" })} />
            </Head>
            {looseThreads.map((thread) => row(thread))}
          </section>
        )}
      </GlideList>
      {menu.node}
      {projectMenu.node}
    </>
  );
}

function Head({ title, hint, children }: { title: string; hint?: string; children?: ReactNode }) {
  return (
    <div className="side-head">
      <h3 title={hint}>{title}</h3>
      {children}
    </div>
  );
}

function HeadAction({ icon, label, pressed, onClick }: { icon: IconName; label: string; pressed?: boolean; onClick: () => void }) {
  return (
    <button type="button" className="side-action" aria-label={label} title={label} aria-pressed={pressed} onClick={onClick}>
      <Icon name={icon} size={14} />
    </button>
  );
}

function Filter({ text, label, onText, onClose }: { text: string; label: string; onText: (text: string) => void; onClose: () => void }) {
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => ref.current?.focus(), []);
  return (
    <label className="search-field side-filter">
      <Icon name="search" size={13} />
      <input
        ref={ref}
        value={text}
        placeholder={label}
        aria-label={label}
        onChange={(event) => onText(event.target.value)}
        onKeyDown={(event) => {
          if (event.key !== "Escape" || event.nativeEvent.isComposing) return;
          event.preventDefault();
          event.stopPropagation();
          onClose();
        }}
      />
    </label>
  );
}
