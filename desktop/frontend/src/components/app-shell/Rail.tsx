/*
 * Global rail: the pages of work (threads, all sessions, context, source control), the plugin entries that ride along
 * and Settings at the bottom. Configuration (agents, plugins) lives in Settings (module-1-shell DESIGN
 * §7.6). The build version lives in Settings → About and the app menu's About panel, not on the working
 * surface. It never collapses on a docked window, so navigation stays in one place while the contextual
 * sidebar next to it opens, closes and resizes.
 */
import type { WorkspacePage } from "../../app/workspace-route";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { pluginIcon, railPlugins } from "../../lib/plugins";
import { useHiddenPluginIds } from "../../lib/rail-plugins";
import type { PluginInfo } from "../../types";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { Tooltip } from "../primitives/Tooltip";
import { keysFor } from "../../workbench/commands/default-keybindings";
import { chordLabel } from "../../workbench/commands/keymap";

type Props = {
  page: WorkspacePage;
  settingsOpen: boolean;
  /** Threads that need the user (gate, failure, interruption). Shown as a count. */
  attention: number;
  /** Worktree sessions on this project. Shown as a quiet dot. */
  worktrees: number;
  /** Core's plugins; the enabled ones with a primary entry get a button below the pages. */
  plugins: PluginInfo[];
  labels: AppCopy;
  onNavigate: (page: WorkspacePage) => void;
  onOpenSettings: () => void;
  onOpenImport: (sourceId: string) => void;
};

export function Rail({ page, settingsOpen, attention, worktrees, plugins, labels, onNavigate, onOpenSettings, onOpenImport }: Props) {
  const pinned = railPlugins(plugins, useHiddenPluginIds(), labels);
  const items: { page: WorkspacePage; icon: IconName; label: string; count?: number; dot?: boolean }[] = [
    { page: "threads", icon: "discussion", label: labels.threadsPage, count: attention },
    { page: "sessions", icon: "sessions", label: labels.allSessions },
    { page: "context", icon: "context", label: labels.contextPage },
    { page: "scm", icon: "worktree", label: labels.sourceControl, dot: worktrees > 0 },
  ];
  const settingsChord = keysFor("app.settings")[0];
  return (
    <nav className="rail" data-region="rail" aria-label={labels.mainNav}>
      <div className="rail-top">
        <div className="rail-items">
          {items.map((item) => {
            const active = page === item.page && !settingsOpen;
            return (
              <Tooltip key={item.page} side="right" decorative label={item.label}>
                <button
                  type="button"
                  className={`rail-btn ${active ? "is-active" : ""}`}
                  data-page={item.page}
                  aria-current={active ? "page" : undefined}
                  aria-label={item.count ? `${item.label} (${item.count})` : item.label}
                  onClick={() => onNavigate(item.page)}
                >
                  <Icon name={item.icon} size={18} />
                  {item.count ? <span className="rail-badge is-count" aria-hidden>{item.count > 9 ? "9+" : item.count}</span> : null}
                  {!item.count && item.dot ? <span className="rail-badge is-dot" aria-hidden /> : null}
                </button>
              </Tooltip>
            );
          })}
        </div>
        {pinned.length > 0 && (
          <div className="rail-plugins" role="group" aria-label={labels.pluginRail}>
            {pinned.map((entry) => (
              <Tooltip key={entry.plugin.manifest.id} side="right" decorative label={entry.title}>
                <button
                  type="button"
                  className="rail-btn"
                  aria-label={entry.title}
                  onClick={() => onOpenImport(entry.sourceId)}
                >
                  <Icon name={pluginIcon(entry.plugin.manifest.icon)} size={18} />
                </button>
              </Tooltip>
            ))}
          </div>
        )}
      </div>
      <div className="rail-bottom">
        <Tooltip side="right" decorative label={settingsChord ? `${labels.settings} ${chordLabel(settingsChord)}` : labels.settings}>
          <button
            type="button"
            className={`rail-btn ${settingsOpen ? "is-active" : ""}`}
            aria-label={labels.settings}
            onClick={onOpenSettings}
          >
            <Icon name="settings" size={18} />
          </button>
        </Tooltip>
      </div>
    </nav>
  );
}
