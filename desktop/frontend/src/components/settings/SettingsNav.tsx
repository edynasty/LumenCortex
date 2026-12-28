/*
 * The settings navigation (module-1-shell DESIGN §7.6): three groups — what the agent is, what it may
 * use, and the workspace and app — with the tools group named. A pane holding an unsaved edit carries
 * a neutral dot that is also read out and named in the tooltip (§7.5).
 */
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { useUnsavedPanes } from "./unsaved-panes";
import type { SettingsPane } from "./SettingsView";

type LabelKey = { [K in keyof AppCopy]: AppCopy[K] extends string ? K : never }[keyof AppCopy];
type NavItem = { pane: SettingsPane; icon: IconName; label: LabelKey };

const NAV: { label?: LabelKey; items: NavItem[] }[] = [
  {
    items: [
      { pane: "general", icon: "tune", label: "settingsGeneral" },
      { pane: "models", icon: "model", label: "settingsModels" },
      { pane: "agents", icon: "agents", label: "settingsAgents" },
    ],
  },
  {
    label: "settingsGroupTools",
    items: [
      { pane: "permissions", icon: "permission", label: "settingsPermissions" },
      { pane: "mcp", icon: "mcp", label: "settingsMcp" },
      { pane: "skills", icon: "skill", label: "settingsSkills" },
      { pane: "plugins", icon: "plugin", label: "settingsPlugins" },
      { pane: "debug", icon: "debug", label: "settingsDebug" },
    ],
  },
  {
    items: [
      { pane: "workspace", icon: "lock", label: "settingsTrust" },
      { pane: "shortcuts", icon: "keyboard", label: "settingsShortcuts" },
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

export function SettingsNav({ pane, labels, workspace, onPaneChange }: {
  pane: SettingsPane;
  labels: AppCopy;
  workspace: string;
  onPaneChange: (pane: SettingsPane) => void;
}) {
  const unsaved = useUnsavedPanes(workspace);
  return (
    <nav className="settings-nav" aria-label={labels.settings}>
      {NAV.map((group, index) => (
        <div key={index} className="settings-nav-group" {...(group.label ? { role: "group", "aria-label": labels[group.label] } : {})}>
          {group.label && <span className="settings-nav-label" aria-hidden>{labels[group.label]}</span>}
          {group.items.map((item) => {
            const label = labels[item.label];
            const dirty = unsaved.has(item.pane);
            return (
              <button
                key={item.pane}
                type="button"
                className={`settings-nav-item ${pane === item.pane ? "is-selected" : ""}`}
                aria-current={pane === item.pane ? "page" : undefined}
                aria-label={dirty ? `${label} · ${labels.draftUnsaved}` : label}
                title={dirty ? `${label} · ${labels.draftUnsaved}` : label}
                onClick={() => onPaneChange(item.pane)}
              >
                <Icon name={item.icon} size={15} />
                <span className="settings-nav-text">{label}</span>
                {dirty && <span className="draft-mark" role="img" aria-label={labels.draftUnsaved} />}
              </button>
            );
          })}
        </div>
      ))}
    </nav>
  );
}
