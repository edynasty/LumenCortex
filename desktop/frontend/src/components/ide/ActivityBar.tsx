/*
 * The IDE's activity bar: VS Code's four views in its order, then Settings at the foot. It is the
 * Agents rail's twin (same 52px column, 36px buttons, 18px icons, the left-edge mark on the current
 * view), so changing workspace swaps the entries, not the furniture. A second click on the current
 * view folds the side bar, as in VS Code.
 */
import { Icon } from "../primitives/Icon";
import { Tooltip } from "../primitives/Tooltip";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { keysFor } from "../../workbench/commands/default-keybindings";
import { IDE_VIEWS } from "../../workbench/contributions/views";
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

export function ActivityBar({ view, sideBarOpen, changes, labels, onSelect, onOpenSettings }: Props) {
  // The views are the workbench's view contributions; the count is this bar's live state.
  const items = IDE_VIEWS.map((entry) => ({ ...entry, count: entry.id === "scm" ? changes : undefined }));
  const settingsChord = keysFor("app.settings")[0];
  return (
    <nav className="rail" data-region="rail" aria-label={labels.ideViews}>
      <div className="rail-top">
        <div className="rail-items">
          {items.map((item) => {
            const label = item.title(labels);
            const chord = keysFor(item.command)[0];
            const current = view === item.id && sideBarOpen;
            return (
              <Tooltip key={item.id} side="right" decorative label={chord ? `${label} ${chordLabel(chord)}` : label}>
                <button
                  type="button"
                  className={`rail-btn ${current ? "is-active" : ""}`}
                  aria-current={current ? "page" : undefined}
                  aria-label={item.count ? `${label} (${item.count})` : label}
                  data-ide-view={item.id}
                  onClick={() => onSelect(item.id)}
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
