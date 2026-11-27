/*
 * The IDE's activity bar: VS Code's four views in its order, then Settings at the foot. It is the
 * Agents rail's twin (same 52px column, 36px buttons, 18px icons, the left-edge mark on the current
 * view), so changing workspace swaps the entries, not the furniture. A second click on the current
 * view folds the side bar, as in VS Code.
 */
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { Tooltip } from "../primitives/Tooltip";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { keysFor, type CommandId } from "../../workbench/commands/default-keybindings";
import { chordLabel } from "../../workbench/commands/keymap";
import type { IdeView } from "../../workbench/store/types";

type Props = {
  view: IdeView;
  /** The side bar shows the view; otherwise no entry is marked current. */
  sideBarOpen: boolean;
  /** Uncommitted changes in the project checkout, counted on Source Control. */
  changes: number;
  labels: AppCopy;
  onSelect: (view: IdeView) => void;
  onOpenSettings: () => void;
};

const VIEW_COMMAND: Record<IdeView, CommandId> = {
  explorer: "ide.view.explorer",
  search: "ide.view.search",
  scm: "ide.view.scm",
  debug: "ide.view.debug",
};

export function ideViewLabel(view: IdeView, labels: AppCopy): string {
  return view === "explorer" ? labels.ideExplorer : view === "search" ? labels.ideSearch : view === "scm" ? labels.sourceControl : labels.ideDebug;
}

export function ActivityBar({ view, sideBarOpen, changes, labels, onSelect, onOpenSettings }: Props) {
  const items: { view: IdeView; icon: IconName; count?: number }[] = [
    { view: "explorer", icon: "explorer" },
    { view: "search", icon: "search" },
    { view: "scm", icon: "worktree", count: changes },
    { view: "debug", icon: "debug" },
  ];
  const settingsChord = keysFor("app.settings")[0];
  return (
    <nav className="rail" data-region="rail" aria-label={labels.ideViews}>
      <div className="rail-top">
        <div className="rail-items">
          {items.map((item) => {
            const label = ideViewLabel(item.view, labels);
            const chord = keysFor(VIEW_COMMAND[item.view])[0];
            const current = view === item.view && sideBarOpen;
            return (
              <Tooltip key={item.view} side="right" decorative label={chord ? `${label} ${chordLabel(chord)}` : label}>
                <button
                  type="button"
                  className={`rail-btn ${current ? "is-active" : ""}`}
                  aria-current={current ? "page" : undefined}
                  aria-label={item.count ? `${label} (${item.count})` : label}
                  data-ide-view={item.view}
                  onClick={() => onSelect(item.view)}
                >
                  <Icon name={item.icon} size={18} />
                  {item.count ? <span className="rail-badge is-count" aria-hidden>{item.count > 9 ? "9+" : item.count}</span> : null}
                </button>
              </Tooltip>
            );
          })}
        </div>
      </div>
      <div className="rail-bottom">
        <Tooltip side="right" decorative label={settingsChord ? `${labels.settings} ${chordLabel(settingsChord)}` : labels.settings}>
          <button
            type="button"
            className="rail-btn"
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
