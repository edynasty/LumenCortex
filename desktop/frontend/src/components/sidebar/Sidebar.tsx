/*
 * The Agents workspace's sidebar, the same on every page: the ways in on top, then the projects with
 * their threads (ProjectTree), Settings at the bottom. The pages keep their own lists to themselves.
 */
import type { WorkspacePage } from "../../app/workspace-route";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { pluginIcon, railPlugins } from "../../lib/plugins";
import { useHiddenPluginIds } from "../../lib/rail-plugins";
import type { PluginInfo } from "../../types";
import { keysFor, type CommandId } from "../../workbench/commands/default-keybindings";
import { chordLabel } from "../../workbench/commands/keymap";
import { AGENTS_PAGES } from "../../workbench/contributions/views";
import { GlideList } from "../primitives/GlideList";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { ProjectTree, type ProjectTreeProps } from "./ProjectTree";

type Props = Omit<ProjectTreeProps, "front"> & {
  selectedSessionId: string;
  /** The page in front; "threads" is a conversation, a new one when `composing`. */
  page: WorkspacePage;
  composing: boolean;
  settingsOpen: boolean;
  plugins: PluginInfo[];
  onNewTask: () => void;
  onNavigate: (page: WorkspacePage) => void;
  onOpenImport: (sourceId: string) => void;
  onOpenSettings: () => void;
};

const keys = (command: CommandId) => {
  const chord = keysFor(command)[0];
  return chord ? chordLabel(chord) : undefined;
};

export function Sidebar({ page, composing, settingsOpen, plugins, selectedSessionId, onNewTask, onNavigate, onOpenImport, onOpenSettings, ...tree }: Props) {
  const { labels, projects: { opening } } = tree;
  const pinned = railPlugins(plugins, useHiddenPluginIds(), labels);
  // While a project opens, the mark is already on what was chosen in it.
  const shown = settingsOpen ? undefined : opening ? (opening.route.kind === "new-task" ? "new" : undefined) : page === "threads" ? (composing ? "new" : undefined) : page;
  return (
    <aside className="sidebar" aria-label={labels.sidebar}>
      <GlideList className="side-nav" role="navigation" aria-label={labels.mainNav} row=".side-row" current=".side-row.is-current">
        <Entry id="new" icon="newThread" label={labels.newTask} keys={keys("session.new")} current={shown === "new"} onClick={onNewTask} />
        {AGENTS_PAGES.filter((entry) => entry.id !== "threads").map((entry) => (
          <Entry key={entry.id} id={entry.id} icon={entry.icon} label={entry.title(labels)} current={shown === entry.id} onClick={() => onNavigate(entry.id)} />
        ))}
        {pinned.map((entry) => (
          <Entry key={entry.plugin.manifest.id} id={entry.plugin.manifest.id} icon={pluginIcon(entry.plugin.manifest.icon)} label={entry.title} current={false} onClick={() => onOpenImport(entry.sourceId)} />
        ))}
      </GlideList>
      <nav className="side-scroll" aria-label={labels.threadsPage}>
        <ProjectTree {...tree} front={page === "threads" && !composing && !settingsOpen ? selectedSessionId : ""} />
      </nav>
      <GlideList className="side-foot" row=".side-row" current=".side-row.is-current">
        <Entry id="settings" icon="settings" label={labels.settings} keys={keys("app.settings")} current={settingsOpen} onClick={onOpenSettings} />
      </GlideList>
    </aside>
  );
}

function Entry({ id, icon, label, keys: chord, current, onClick }: { id: string; icon: IconName; label: string; keys?: string; current: boolean; onClick: () => void }) {
  return (
    <button type="button" className={`side-row is-entry ${current ? "is-current" : ""}`} data-page={id} aria-current={current ? "page" : undefined} onClick={onClick}>
      <span className="side-lead"><Icon name={icon} size={16} /></span>
      <span className="side-title">{label}</span>
      {chord && <kbd className="side-key" aria-hidden="true">{chord}</kbd>}
    </button>
  );
}
