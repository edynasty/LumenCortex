/*
 * Settings: the product's real configuration surfaces (appearance, the provider/model catalogue, tool
 * permissions, MCP servers, skills, plugins, workspace trust, keyboard shortcuts and identity). One view
 * with two hosts: the sheet over the welcome screen, and a tab in the main pane while a project is open.
 * A pane mounts only while shown; its unsaved edits live in the draft store (module-1-shell DESIGN §7.3),
 * so they survive pane switches, closing Settings and moving between the Agents and IDE hosts.
 */
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import type { ThemePreference } from "../../lib/theme";
import type { ConfigState, Health, SessionRuntime } from "../../types";
import type { PluginCatalogController } from "../plugins/usePluginCatalog";
import { ExtensionsWorkspace } from "../extensions/ExtensionsWorkspace";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import type { IconName } from "../primitives/icons";
import { ProviderSettingsPanel } from "../provider/ProviderSettingsPanel";
import { extensionsLabels } from "./extensions-labels";
import { PluginsList } from "./PluginsPane";
import { AboutPane, GeneralPane, WorkspacePane } from "./SettingsPanes";
import { useUnsavedPanes } from "./unsaved-panes";
import { ShortcutsPane, type ShortcutGroup } from "./ShortcutsPane";
import { commandCategory, commandTitle } from "../../app/command-titles";
import { DEFAULT_KEYBINDINGS, keysFor, type CommandId } from "../../workbench/commands/default-keybindings";
import { chordLabel } from "../../workbench/commands/keymap";

export type SettingsPane = "general" | "models" | "permissions" | "mcp" | "skills" | "plugins" | "workspace" | "shortcuts" | "about";

const NAV: { pane: SettingsPane; icon: IconName; label: keyof AppCopy }[] = [
  { pane: "general", icon: "tune", label: "settingsGeneral" },
  { pane: "models", icon: "model", label: "settingsModels" },
  { pane: "permissions", icon: "permission", label: "settingsPermissions" },
  { pane: "mcp", icon: "mcp", label: "settingsMcp" },
  { pane: "skills", icon: "skill", label: "settingsSkills" },
  { pane: "plugins", icon: "plugin", label: "settingsPlugins" },
  { pane: "workspace", icon: "lock", label: "settingsTrust" },
  { pane: "shortcuts", icon: "keyboard", label: "settingsShortcuts" },
  { pane: "about", icon: "about", label: "settingsAbout" },
];

const CATEGORY_ORDER: { key: ShortcutGroup["key"]; label: keyof AppCopy }[] = [
  { key: "tabs", label: "shortcutsTabs" },
  { key: "navigation", label: "shortcutsNavigation" },
  { key: "view", label: "shortcutsView" },
  { key: "app", label: "shortcutsApp" },
];

/** The keymap's commands with a default key, grouped for the shortcuts pane. */
function shortcutGroups(labels: AppCopy): ShortcutGroup[] {
  const ids: CommandId[] = [];
  for (const row of DEFAULT_KEYBINDINGS) if (!ids.includes(row.command)) ids.push(row.command);
  return CATEGORY_ORDER.map(({ key, label }) => ({
    key,
    title: labels[label] as string,
    rows: ids
      .filter((id) => commandCategory(id) === key)
      .map((id) => ({ id, title: commandTitle(id, labels), keys: keysFor(id).map(chordLabel) })),
  }));
}

export type SettingsViewProps = {
  host: "sheet" | "tab";
  pane: SettingsPane;
  locale: Locale;
  labels: AppCopy;
  themePreference: ThemePreference;
  workspace: string;
  config: ConfigState;
  trusting: boolean;
  health?: Health;
  /** The app's plugin catalog, shared with the rail so enablement updates both. */
  plugins: PluginCatalogController;
  sessionId: string;
  runtime: SessionRuntime;
  onPaneChange: (pane: SettingsPane) => void;
  /** Closes the sheet. Not used by the tab host, which closes with its tab. */
  onClose?: () => void;
  onLocaleChange: (locale: Locale) => void;
  onThemePreferenceChange: (theme: ThemePreference) => void;
  onTrust: () => void;
  onConfigChanged: () => void;
  onError: (message: string) => void;
};

export function SettingsView(props: SettingsViewProps) {
  const { pane, labels, workspace } = props;
  const title = labels[NAV.find((item) => item.pane === pane)!.label] as string;
  const extensionsTab = pane === "permissions" || pane === "mcp" || pane === "skills" ? pane : null;
  const unsaved = useUnsavedPanes(workspace);

  return (
    <div className={props.host === "tab" ? "settings-page" : "settings-view"} role={props.host === "tab" ? "region" : undefined} aria-label={props.host === "tab" ? labels.settings : undefined}>
      <nav className="settings-nav" aria-label={labels.settings}>
        <h2>{labels.settings}</h2>
        {NAV.map((item) => {
          const label = labels[item.label] as string;
          const dirty = unsaved.has(item.pane);
          return (
            <button
              key={item.pane}
              type="button"
              className={`settings-nav-item ${pane === item.pane ? "is-selected" : ""}`}
              aria-current={pane === item.pane ? "page" : undefined}
              title={dirty ? `${label} · ${labels.draftUnsaved}` : label}
              onClick={() => props.onPaneChange(item.pane)}
            >
              <Icon name={item.icon} size={15} />
              {label}
              {dirty && <span className="draft-mark" role="img" aria-label={labels.draftUnsaved} />}
            </button>
          );
        })}
      </nav>
      <div className="settings-content">
        <header className="settings-head">
          <h3>{title}</h3>
          {props.host === "sheet" && props.onClose && <IconButton icon={<Icon name="close" />} label={labels.close} onClick={props.onClose} />}
        </header>
        <div className="settings-scroll">
          {pane === "general" && (
            <GeneralPane
              locale={props.locale}
              labels={labels}
              workspace={workspace}
              themePreference={props.themePreference}
              config={props.config}
              onLocaleChange={props.onLocaleChange}
              onThemePreferenceChange={props.onThemePreferenceChange}
              onOpenModels={() => props.onPaneChange("models")}
              onConfigChanged={props.onConfigChanged}
              onError={props.onError}
            />
          )}
          {/* The global catalogue needs no project (Core reads the global file alone); the project scope
              inside the panel stays disabled until one is open. */}
          {pane === "models" && (
            <ProviderSettingsPanel
              locale={props.locale}
              workspace={workspace}
              config={props.config}
              trusting={props.trusting}
              onTrust={props.onTrust}
              onConfigChanged={props.onConfigChanged}
              onError={props.onError}
            />
          )}
          {extensionsTab && (workspace ? (
            <ExtensionsWorkspace
              tab={extensionsTab}
              workspace={workspace}
              sessionId={props.sessionId}
              runtime={props.runtime}
              trusted={props.config.trusted}
              trusting={props.trusting}
              onTrust={props.onTrust}
              labels={extensionsLabels(labels)}
              onError={props.onError}
            />
          ) : (
            <p className="pane-intro">{labels.settingsNoProject}</p>
          ))}
          {pane === "plugins" && (workspace ? (
            <PluginsList locale={props.locale} labels={labels} controller={props.plugins} />
          ) : (
            <p className="pane-intro">{labels.settingsNoProject}</p>
          ))}
          {pane === "workspace" && (
            <WorkspacePane labels={labels} workspace={workspace} config={props.config} trusting={props.trusting} onTrust={props.onTrust} />
          )}
          {pane === "shortcuts" && <ShortcutsPane labels={labels} groups={shortcutGroups(labels)} separator={labels.shortcutsSeparator} />}
          {pane === "about" && <AboutPane labels={labels} locale={props.locale} health={props.health} workspace={workspace} onError={props.onError} />}
        </div>
      </div>
    </div>
  );
}
