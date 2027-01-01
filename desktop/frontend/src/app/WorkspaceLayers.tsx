/*
 * The window-level layers over any route: Settings (the project's view, and the sheet on the welcome
 * screen), the command palette with Go to File, the OMP import dialog, the worktree cleanup dialog and the
 * error toast. Kept out of WorkspaceView so that file stays a route/props assembly rather than a second
 * render tree.
 */
import type { PaletteAction } from "../components/app-shell/CommandPalette";
import { CommandPalette } from "../components/app-shell/CommandPalette";
import { requestSettingsReveal } from "../components/settings/settings-reveal-request";
import { OmpImportDialog } from "../components/omp/OmpImportDialog";
import type { AgentCatalogController } from "./hooks/useAgentCatalog";
import type { PluginCatalogController } from "../components/plugins/usePluginCatalog";
import { SettingsSheet, type SettingsPane } from "../components/settings/SettingsSheet";
import type { ThreadGroup } from "../lib/thread-groups";
import type { WorktreeCleanupTarget } from "../components/worktree/WorktreeCleanupDialog";
import { presentError } from "../lib/error-presentation";
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import type { ThemePreference } from "../lib/theme";
import type { ConfigState, FileResult, Health, SessionRuntimeView } from "../types";
import { SETTINGS_REF } from "../workbench/ide/resources";
import { workbench } from "../workbench/store/store";
import type { WorkbenchState } from "../workbench/store/types";
import { activeEditor } from "../workbench/store/ide-reducer";
import type { OmpImportSheet } from "./hooks/useWorkspaceController";
import { settingsPaneOf } from "./route-tabs";
import { setIdeSettingsWanted, settingsMount } from "./settings-host";
import type { SettingsState } from "./useWorkspaceCommands";
import type { WorkspaceRoute } from "./workspace-route";
import { WorkspaceOverlays } from "./WorkspaceOverlays";
import type { AppNotice } from "./NoticeToast";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { SettingsView } from "../components/settings/SettingsView";
import { useSettingsNotice } from "../components/settings/DaemonSection";
import { UpdateBanner } from "../components/settings/SoftwareUpdate";

type Props = {
  route: WorkspaceRoute;
  /** Which workspace is in front and the IDE's editors: Settings is an IDE editor there (RC-KEEP-02). */
  workbenchState: WorkbenchState;
  settings: SettingsState;
  paletteOpen: boolean;
  paletteActions: PaletteAction[];
  /** Go to File (⌘P): open while set; `recent` is the IDE's recently used files, `findFiles` its checkout's search. */
  quickOpen: {
    open: boolean;
    recent: string[];
    findFiles: (pattern: string, path: string, limit: number) => Promise<FileResult>;
    onOpen: (path: string) => void;
    onClose: () => void;
  };
  groups: ThreadGroup[];
  error: string;
  notice: AppNotice | null;
  recovery?: { label: string; run: () => void };
  labels: AppCopy;
  locale: Locale;
  themePreference: ThemePreference;
  workspace: string;
  workspaceGeneration?: number;
  config: ConfigState;
  configError?: string;
  trusting: boolean;
  health?: Health;
  /** The shared plugin catalog: Settings → Plugins and the rail read the same state. */
  plugins: PluginCatalogController;
  /** Core's agent catalog, shared with every composer's agent choice: Settings → Agents edits it. */
  agents: AgentCatalogController;
  sessionId: string;
  runtime: SessionRuntimeView;
  ompImport: OmpImportSheet;
  worktreeCleanupTarget: WorktreeCleanupTarget | null;
  onSettingsChange: (settings: SettingsState) => void;
  onCloseSettings: () => void;
  onOpenSettings: (pane: SettingsPane) => void;
  /** Opens the open project again (Settings → Debugging: the debugger is built when a project opens). */
  onReopenProject: () => void;
  onLocaleChange: (locale: Locale) => void;
  onThemePreferenceChange: (theme: ThemePreference) => void;
  onTrust: () => void;
  onTrustInline: () => Promise<string>;
  onConfigChanged: () => void;
  onDaemonRestarted?: () => Promise<void>;
  onError: (message: string) => void;
  onPaletteOpenChange: (open: boolean) => void;
  onSetRoute: (route: WorkspaceRoute) => void;
  /** Opens a thread chosen in the palette: a tab in Agents, the Agent panel in the IDE (WorkspaceView). */
  onOpenThread: (sessionId: string) => void;
  onWorktreeCleanupTargetChange: (target: WorktreeCleanupTarget | null) => void;
  onWorktreeCleanupCompleted: (deletedSessionIds: string[]) => void;
  onCrossWorkspaceDeleted?: (deletedSessionIds: string[], targetWorkspace: string) => void;
  onClearError: () => void;
  onDismissNotice: () => void;
};

export function WorkspaceLayers(props: Props) {
  const { settings, labels, workbenchState } = props;
  const openImport = (sourceId: string) => props.ompImport.openFor(sourceId);
  // Settings in a project is one view, mounted from its first open and kept while the project is open
  // (hidden when no host shows it), so unsaved edits survive closing and reopening it in either
  // workspace. Switching projects remounts it (the key): the contents belong to the previous project.
  const settingsPane = props.route.kind === "settings" ? props.route.pane : null;
  const ideSettings = workbenchState.ide.groups.flatMap((group) => group.editors).find((editor) => editor.ref.kind === "settings");
  const ideActive = activeEditor(workbenchState.ide);
  const ideShowing = workbenchState.mode === "ide" && ideActive?.ref.kind === "settings";
  const pane = ideShowing ? settingsPaneOf(ideActive.position.view) : settingsPane ?? "general";
  const [opened, setOpened] = useState(false);
  const settingsVisible = props.workspace ? (workbenchState.mode === "ide" ? ideShowing : !!settingsPane) : settings.open;
  const notice = useSettingsNotice({ ...props, settingsVisible });
  // A missing global document has an empty digest, but still has a selected path.
  const settingsWorkspace = props.config.globalPath && !props.config.workspace ? "" : props.workspace;
  // Only a real project change resets the view; the first render keeps what the route effects set.
  const workspaceSeen = useRef(props.workspace);
  useEffect(() => {
    if (workspaceSeen.current === props.workspace) return;
    workspaceSeen.current = props.workspace;
    setOpened(settingsPane !== null || ideSettings !== undefined);
  }, [props.workspace, settingsPane, ideSettings]);
  useEffect(() => {
    if (settingsPane || ideSettings) setOpened(true);
  }, [settingsPane, ideSettings]);
  // Every render: the host elements come and go with the shell and the IDE's active editor.
  useLayoutEffect(() => setIdeSettingsWanted(ideShowing));
  return (
    <>
      {!settingsVisible && notice && <div className="window-config-notice">{notice}</div>}
      <UpdateBanner labels={labels} hidden={settingsVisible} onOpen={() => {
        props.onOpenSettings("about");
        requestSettingsReveal("about.update");
      }} />
      {opened && props.workspace && createPortal(
        <SettingsView
          key={props.workspace}
          host="tab"
          pane={pane}
          locale={props.locale}
          labels={labels}
          themePreference={props.themePreference}
          workspace={settingsWorkspace}
          config={props.config}
          configFailed={Boolean(props.configError)}
          notice={settingsVisible ? notice : undefined}
          trusting={props.trusting}
          health={props.health}
          plugins={props.plugins}
          agents={props.agents}
          onOpenImport={openImport}
          sessionId={props.sessionId}
          runtime={props.runtime}
          onPaneChange={(next) => ideShowing
            ? workbench.dispatch({ type: "ideOpen", ref: SETTINGS_REF, position: { view: next } })
            : props.onSetRoute({ kind: "settings", pane: next })}
          onLocaleChange={props.onLocaleChange}
          onThemePreferenceChange={props.onThemePreferenceChange}
          onTrust={props.onTrust}
          onConfigChanged={props.onConfigChanged}
          onError={props.onError}
          onReopenProject={props.onReopenProject}
        />,
        settingsMount(),
      )}
      {settings.mounted && (
        <SettingsSheet
          open={settings.open}
          pane={settings.pane}
          locale={props.locale}
          labels={labels}
          themePreference={props.themePreference}
          workspace={settingsWorkspace}
          config={props.config}
          configFailed={Boolean(props.configError)}
          notice={settingsVisible ? notice : undefined}
          trusting={props.trusting}
          health={props.health}
          plugins={props.plugins}
          agents={props.agents}
          onOpenImport={openImport}
          sessionId={props.sessionId}
          runtime={props.runtime}
          onPaneChange={(pane) => props.onSettingsChange({ ...settings, pane })}
          onClose={props.onCloseSettings}
          onLocaleChange={props.onLocaleChange}
          onThemePreferenceChange={props.onThemePreferenceChange}
          onTrust={props.onTrust}
          onConfigChanged={props.onConfigChanged}
          onError={props.onError}
        />
      )}
      {/* ⌘K and ⌘P open the same overlay (module-1-shell DESIGN §8.2); the palette wins when both are asked for. */}
      {(props.paletteOpen || (props.quickOpen.open && props.workspace)) && (
        <CommandPalette
          key={props.paletteOpen ? "commands" : "files"}
          entry={props.paletteOpen ? "commands" : "files"}
          labels={labels}
          locale={props.locale}
          groups={props.groups}
          actions={props.paletteActions}
          recentFiles={props.workspace ? props.quickOpen.recent : null}
          findFiles={props.quickOpen.findFiles}
          onOpenThread={props.onOpenThread}
          onOpenFile={props.quickOpen.onOpen}
          onOpenSetting={(entry) => {
            props.onOpenSettings(entry.pane);
            requestSettingsReveal(entry.id);
          }}
          onClose={() => {
            props.onPaletteOpenChange(false);
            props.quickOpen.onClose();
          }}
        />
      )}
      <WorkspaceOverlays
        workspace={props.workspace}
        workspaceGeneration={props.workspaceGeneration}
        worktreeCleanupTarget={props.worktreeCleanupTarget}
        error={presentError(labels, props.error)}
        notice={props.notice}
        labels={labels}
        onWorktreeCleanupClose={() => props.onWorktreeCleanupTargetChange(null)}
        onWorktreeCleanupCompleted={props.onWorktreeCleanupCompleted}
        onCrossWorkspaceDeleted={props.onCrossWorkspaceDeleted}
        errorActionLabel={props.recovery?.label}
        onErrorAction={props.recovery?.run}
        onClearError={props.onClearError}
        onDismissNotice={props.onDismissNotice}
      />
      <OmpImportDialog
        open={props.ompImport.open}
        workspace={props.workspace}
        workspaceGeneration={props.workspaceGeneration}
        plugins={props.plugins.catalog?.plugins ?? []}
        pluginsLoading={props.plugins.state === "loading"}
        labels={labels}
        locale={props.locale}
        initialSourceId={props.ompImport.sourceId}
        trusted={props.config.workspace === props.workspace && props.workspace ? props.config.trusted : undefined}
        trusting={props.trusting}
        onTrust={props.config.workspace === props.workspace && props.workspace ? props.onTrustInline : undefined}
        onClose={() => props.ompImport.setOpen(false)}
        onImported={props.ompImport.openSession}
        onOpenPlugins={() => { props.ompImport.setOpen(false); props.onOpenSettings("plugins"); }}
      />
    </>
  );
}
