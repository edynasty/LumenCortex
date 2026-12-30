/*
 * The Agents workspace's sidebar, the same on every page: the ways in on top, then the projects with
 * their threads (ProjectTree), Settings at the bottom. The pages keep their own lists to themselves.
 */
import { useLayoutEffect, useRef } from "react";
import type { WorkspacePage } from "../../app/workspace-route";
import { pluginIcon, railPlugins } from "../../lib/plugins";
import { useHiddenPluginIds } from "../../lib/rail-plugins";
import type { PluginInfo } from "../../types";
import { keysFor, type CommandId } from "../../workbench/commands/default-keybindings";
import { chordLabel } from "../../workbench/commands/keymap";
import { AGENTS_PAGES } from "../../workbench/contributions/views";
import { useMuseAttention } from "../../app/hooks/useMuseAttention";
import { museCopy } from "../muse/copy";
import { GlideList } from "../primitives/GlideList";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { ProjectTree, type ProjectTreeProps } from "./ProjectTree";
import { useImportPlacement } from "./useImportPlacement";

type Props = Omit<ProjectTreeProps, "front" | "onImportProject"> & {
  selectedSessionId: string;
  /** The page in front; "threads" is a conversation, a new one when `composing`. */
  page: WorkspacePage;
  composing: boolean;
  settingsOpen: boolean;
  plugins: PluginInfo[];
  pluginsLoading?: boolean;
  onNewTask: () => void;
  onNavigate: (page: WorkspacePage) => void;
  onOpenImport: (sourceId: string, projectPath?: string) => void;
  onOpenSettings: () => void;
};

const keys = (command: CommandId) => {
  const chord = keysFor(command)[0];
  return chord ? chordLabel(chord) : undefined;
};

const pages = AGENTS_PAGES.filter((entry) => entry.id !== "threads");

export function Sidebar({ page, composing, settingsOpen, plugins, pluginsLoading, selectedSessionId, onNewTask, onNavigate, onOpenImport, onOpenSettings, ...tree }: Props) {
  const { labels, projects: { opening } } = tree;
  // During an owner change keep the last rail's geometry, not its authority. Hidden preferences
  // still apply, and the new catalog (including an empty or failed one) replaces it atomically.
  const waiting = Boolean(opening || pluginsLoading);
  const attention = useMuseAttention(!waiting && page !== "muse");
  const previous = useRef<PluginInfo[]>([]);
  useLayoutEffect(() => { if (!waiting) previous.current = plugins; }, [waiting, plugins]);
  const pinned = railPlugins(waiting ? previous.current : plugins, useHiddenPluginIds(), labels);
  const hasImport = pinned.some((entry) => entry.plugin.builtin);
  const placement = useImportPlacement(pages.length + 1, tree.locale, labels.importTitle, hasImport && !waiting, () => onOpenImport(""));
  // While a project opens, the mark is already on what was chosen in it.
  const shown = settingsOpen ? undefined : opening ? (opening.route.kind === "new-task" ? "new" : undefined) : page === "threads" ? (composing ? "new" : undefined) : page;
  const rows = [
    <Entry key="new" id="new" index={0} drop={placement.marker(0)} icon="newThread" label={labels.newTask} keys={keys("session.new")} current={shown === "new"} onClick={onNewTask} />,
    ...pages.map((entry, i) => (
      <Entry key={entry.id} id={entry.id} index={i + 1} drop={placement.marker(i + 1)} icon={entry.icon} label={entry.title(labels)} current={shown === entry.id}
        badge={entry.id === "muse" ? attention : undefined} onClick={() => onNavigate(entry.id)} />
    )),
  ];
  if (hasImport && !placement.footer) rows.splice(placement.slot, 0, placement.entry);
  return (
    <aside className="sidebar" aria-label={labels.sidebar}>
      <GlideList className="side-nav" role="navigation" aria-label={labels.mainNav} row=".side-row, .side-action" current=".side-row.is-current" {...placement.nav}>
        {rows}
        {pinned.filter((entry) => !entry.plugin.builtin).map(({ plugin, sourceId, title }) => (
          <Entry key={plugin.manifest.id} id={plugin.manifest.id} icon={pluginIcon(plugin.manifest.icon)} label={`${title} · ${plugin.importSource?.name}`} current={false} disabled={waiting} onClick={() => onOpenImport(sourceId)} />
        ))}
      </GlideList>
      <nav className="side-scroll" aria-label={labels.threadsPage}>
        <ProjectTree {...tree} front={page === "threads" && !composing && !settingsOpen ? selectedSessionId : ""}
          onImportProject={hasImport && !waiting ? (path) => onOpenImport("", path) : undefined} />
      </nav>
      <GlideList className="side-foot" row=".side-row, .side-action" current=".side-row.is-current" {...placement.foot}>
        <button type="button" className={`side-row side-settings ${settingsOpen ? "is-current" : ""}`} data-page="settings" aria-current={settingsOpen ? "page" : undefined}
          aria-label={labels.settings} title={[labels.settings, keys("app.settings")].filter(Boolean).join(" · ")} onClick={onOpenSettings}>
          <Icon name="settings" size={16} />
        </button>
        {hasImport && placement.footer && placement.entry}
      </GlideList>
      {placement.menu}
    </aside>
  );
}

function Entry({ id, index, drop, disabled, icon, label, keys: chord, badge, current, onClick }: {
  badge?: string;
  id: string; index?: number; drop?: string; disabled?: boolean; icon: IconName; label: string; keys?: string; current: boolean; onClick: () => void;
}) {
  return (
    <button type="button" className={`side-row is-entry ${current ? "is-current" : ""}`} data-page={id} data-mark-key={id} data-nav-index={index} data-drop={drop}
      disabled={disabled} aria-current={current ? "page" : undefined} onClick={onClick}>
      <span className="side-lead"><Icon name={icon} size={16} /></span>
      <span className="side-title">{label}</span>
      {badge && <span className="muse-count" aria-label={museCopy.badge + badge}>{badge}</span>}
      {chord && <kbd className="side-key" aria-hidden="true">{chord}</kbd>}
    </button>
  );
}
