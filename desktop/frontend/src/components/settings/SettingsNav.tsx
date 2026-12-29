/*
 * The settings navigation (module-1-shell DESIGN §7.6): four named groups, one highlight that travels to
 * the pane shown. One stop for Tab; the arrow keys, Home and End change the pane. A pane holding an unsaved
 * edit carries a neutral dot that is also read out and named in the tooltip (§7.5).
 */
import type { KeyboardEvent } from "react";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { GlideList } from "../primitives/GlideList";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { settingsCopy, type SettingsCopy } from "./settings-copy";
import { useUnsavedPanes } from "./unsaved-panes";
import type { SettingsPane } from "./SettingsView";

type LabelKey = { [K in keyof AppCopy]: AppCopy[K] extends string ? K : never }[keyof AppCopy];
type NavItem = { pane: SettingsPane; icon: IconName; label: LabelKey };

const NAV: { label: keyof SettingsCopy; items: NavItem[] }[] = [
  {
    label: "groupApp",
    items: [
      { pane: "general", icon: "tune", label: "settingsGeneral" },
      { pane: "shortcuts", icon: "keyboard", label: "settingsShortcuts" },
    ],
  },
  {
    label: "groupAgent",
    items: [
      { pane: "models", icon: "model", label: "settingsModels" },
      { pane: "agents", icon: "agents", label: "settingsAgents" },
      { pane: "permissions", icon: "permission", label: "settingsPermissions" },
      { pane: "skills", icon: "skill", label: "settingsSkills" },
    ],
  },
  {
    label: "groupConnections",
    items: [
      { pane: "mcp", icon: "mcp", label: "settingsMcp" },
      { pane: "plugins", icon: "plugin", label: "settingsPlugins" },
    ],
  },
  {
    label: "groupSystem",
    items: [
      { pane: "workspace", icon: "lock", label: "settingsTrust" },
      { pane: "debug", icon: "debug", label: "settingsDebug" },
      { pane: "about", icon: "about", label: "settingsAbout" },
    ],
  },
];

const ITEMS = NAV.flatMap((group) => group.items);

export function paneTitle(pane: SettingsPane, labels: AppCopy): string {
  return labels[ITEMS.find((item) => item.pane === pane)!.label];
}

export function paneIcon(pane: SettingsPane): IconName {
  return ITEMS.find((item) => item.pane === pane)!.icon;
}

/** Every pane, in navigation order. */
export const SETTINGS_PANES: readonly SettingsPane[] = ITEMS.map((item) => item.pane);

/** The pane a key moves to; undefined for any other key. The ends do not wrap. */
export function paneAfterKey(pane: SettingsPane, key: string): SettingsPane | undefined {
  const at = SETTINGS_PANES.indexOf(pane);
  const last = SETTINGS_PANES.length - 1;
  switch (key) {
    case "ArrowDown": return SETTINGS_PANES[Math.min(at + 1, last)];
    case "ArrowUp": return SETTINGS_PANES[Math.max(at - 1, 0)];
    case "Home": return SETTINGS_PANES[0];
    case "End": return SETTINGS_PANES[last];
    default: return undefined;
  }
}

export function SettingsNav({ pane, locale, labels, workspace, onPaneChange }: {
  pane: SettingsPane;
  locale: Locale;
  labels: AppCopy;
  workspace: string;
  onPaneChange: (pane: SettingsPane) => void;
}) {
  const unsaved = useUnsavedPanes(workspace);
  const own = settingsCopy[locale];

  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    const next = paneAfterKey(pane, event.key);
    if (!next) return;
    event.preventDefault();
    event.currentTarget.querySelector<HTMLElement>(`[data-mark-key="${next}"]`)?.focus();
    if (next !== pane) onPaneChange(next);
  }

  return (
    <nav className="settings-nav" aria-label={labels.settings} onKeyDown={onKeyDown}>
      <GlideList row=".settings-nav-item" current=".settings-nav-item.is-selected">
        {NAV.map((group) => (
          <div key={group.label} className="settings-nav-group" role="group" aria-label={own[group.label]}>
            <span className="settings-nav-label" aria-hidden>{own[group.label]}</span>
            {group.items.map((item) => {
              const label = labels[item.label];
              const dirty = unsaved.has(item.pane);
              const name = dirty ? `${label} · ${labels.draftUnsaved}` : label;
              return (
                <button
                  key={item.pane}
                  type="button"
                  data-mark-key={item.pane}
                  className={`settings-nav-item ${pane === item.pane ? "is-selected" : ""}`}
                  aria-current={pane === item.pane ? "page" : undefined}
                  aria-label={name}
                  title={name}
                  tabIndex={pane === item.pane ? 0 : -1}
                  onClick={() => onPaneChange(item.pane)}
                >
                  <span className="settings-nav-tile"><Icon name={item.icon} size={14} /></span>
                  <span className="settings-nav-text">{label}</span>
                  {dirty && <span className="draft-mark" role="img" aria-label={labels.draftUnsaved} />}
                </button>
              );
            })}
          </div>
        ))}
      </GlideList>
    </nav>
  );
}
