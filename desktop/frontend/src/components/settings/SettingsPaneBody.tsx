/*
 * The body of the shown settings pane. A pane mounts only while shown; its unsaved edits live in the
 * draft store (module-1-shell DESIGN §7.3), so switching panes, searching or closing Settings keeps them.
 */
import { useMemo, useState } from "react";
import { composerModelOptions, effortsOfModel, pickerModelOptions, readRecentModels } from "../../app/model-selection";
import { DebugPane } from "./DebugPane";
import { AgentsPage } from "../agents/AgentsPage";
import { ExtensionsWorkspace } from "../extensions/ExtensionsWorkspace";
import { ProviderSettingsPanel } from "../provider/ProviderSettingsPanel";
import { providerCopy } from "../provider/provider-copy";
import { extensionsLabels } from "./extensions-labels";
import { PluginsPane } from "./PluginsPane";
import { shortcutGroups } from "./settings-registry";
import { AboutPane, GeneralPane, WorkspacePane } from "./SettingsPanes";
import { ShortcutsPane } from "./ShortcutsPane";
import type { SettingsViewProps } from "./SettingsView";

export function SettingsPaneBody(props: SettingsViewProps) {
  const { pane, labels, workspace } = props;
  const noProject = <p className="setting-note">{labels.settingsNoProject}</p>;
  switch (pane) {
    case "general":
      return (
        <GeneralPane
          locale={props.locale}
          labels={labels}
          workspace={workspace}
          themePreference={props.themePreference}
          config={props.config}
          configFailed={props.configFailed}
          onLocaleChange={props.onLocaleChange}
          onThemePreferenceChange={props.onThemePreferenceChange}
          onOpenModels={() => props.onPaneChange("models")}
          onConfigChanged={props.onConfigChanged}
          onError={props.onError}
        />
      );
    case "models":
      // The global catalogue needs no project (Core reads the global file alone); the project scope
      // inside the panel stays disabled until one is open.
      return (
        <ProviderSettingsPanel
          key={workspace}
          locale={props.locale}
          workspace={workspace}
          config={props.config}
          trusting={props.trusting}
          onTrust={props.onTrust}
          onConfigChanged={props.onConfigChanged}
          onError={props.onError}
        />
      );
    case "agents":
      return <AgentsPane key={workspace} {...props} />;
    case "permissions":
    case "mcp":
    case "skills":
      return workspace || pane !== "skills" ? (
        <ExtensionsWorkspace
          key={workspace}
          tab={pane}
          locale={props.locale}
          workspace={workspace}
          sessionId={props.sessionId}
          runtime={props.runtime}
          trusted={props.config.trusted}
          trusting={props.trusting}
          onTrust={props.onTrust}
          onConfigChanged={props.onConfigChanged}
          labels={extensionsLabels(labels)}
          onError={props.onError}
        />
      ) : noProject;
    case "plugins":
      return workspace
        ? <PluginsPane locale={props.locale} labels={labels} controller={props.plugins} onOpenImport={props.onOpenImport} />
        : noProject;
    case "debug":
      return (
        <DebugPane
          locale={props.locale}
          labels={labels}
          where={{ globalPath: props.config.globalPath, workspace }}
          onReopenProject={props.onReopenProject}
          onError={props.onError}
        />
      );
    case "workspace":
      return <WorkspacePane labels={labels} workspace={workspace} config={props.config} trusting={props.trusting} onTrust={props.onTrust} />;
    case "shortcuts":
      return <ShortcutsPane labels={labels} groups={shortcutGroups(labels)} separator={labels.shortcutsSeparator} />;
    case "about":
      return <AboutPane labels={labels} locale={props.locale} health={props.health} workspace={workspace} onError={props.onError} />;
  }
}

/**
 * Settings → Agents: Core's agent catalog and its editor. The model choices are the configured models;
 * an agent without candidates inherits the run's model, for which the default model's effort levels
 * are the levels offered (no composer is in view here).
 */
function AgentsPane(props: SettingsViewProps) {
  const { labels, config } = props;
  const models = useMemo(
    () => composerModelOptions(pickerModelOptions(config, { missingKey: labels.modelMissingKey, noToolCalling: labels.modelNoToolCalling }), labels),
    [config, labels],
  );
  // The composer keeps the recent list; this pane reads it when it opens.
  const [recent] = useState(readRecentModels);
  return (
    <AgentsPage
      locale={props.locale}
      labels={labels}
      agents={props.agents}
      defaultModel={config.model}
      staleMessage={providerCopy[props.locale].advancedStale}
      onError={props.onError}
      models={models}
      recentModelRefs={recent}
      effortOptions={effortsOfModel(config.model, config.models)}
      onOpenProviders={() => props.onPaneChange("models")}
      prompt={{
        workspace: props.workspace,
        // The open thread adds its Task State block and worktree to the prompt Core describes.
        sessionId: props.sessionId,
        trusted: config.trusted,
        trusting: props.trusting,
        onTrust: props.onTrust,
      }}
    />
  );
}
