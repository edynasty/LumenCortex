import { useRef, type FormEvent, type Ref } from "react";
import type { InspectorTab } from "../components/inspector/inspector-types";
import type { OmpImportSheet } from "./hooks/useWorkspaceController";
import type { SidebarGroup } from "../components/sidebar/Sidebar";
import type { WorktreeCleanupTarget } from "../components/worktree/WorktreeCleanupDialog";
import { usePluginCatalog } from "../components/plugins/usePluginCatalog";
import { useIdeController } from "./hooks/useIdeController";
import { useWorkspaceDebug } from "./hooks/useWorkspaceDebug";
import { usePanelDock } from "./hooks/usePanelDock";
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import type { LayoutPreference } from "../lib/layout-preference";
import type { LSPWorkspaceStatus } from "../lib/lsp-status";
import type { ThemePreference } from "../lib/theme";
import type { AgentPolicy, ConfigState, Delegation, Health, LSPDiagnostic, RuntimeEvent, Session } from "../types";
import type { InspectorSubject } from "./hooks/useInspectorSubject";
import type { AgentCatalogController } from "./hooks/useAgentCatalog";
import type { Conversation } from "./hooks/useConversation";
import type { ConfiguredModelOption } from "./model-selection";
import { agentName } from "./agent-catalog";
import { AgentPanel } from "./AgentPanel";
import { WorkspaceChrome } from "./WorkspaceChrome";
import { AgentsInspector } from "./AgentsInspector";
import { WorkspaceLayers } from "./WorkspaceLayers";
import { WorkspaceRouteContent } from "./WorkspaceRouteContent";
import { useWorkspacePages, type WorkspacePagesInput } from "./useWorkspacePages";
import { useWorkspaceCommands, type SettingsState } from "./useWorkspaceCommands";
import type { WorkspaceRoute } from "./workspace-route";
import type { WorkbenchState } from "../workbench/store/types";
import type { AppNotice } from "./NoticeToast";
import { workbench } from "../workbench/store/store";
import type { ProjectSwitchConfirm } from "./hooks/useProjectSwitch";
import type { ShellActions } from "../components/app-shell/AppShell";
import { WorkspaceWelcome } from "./WorkspaceWelcome";
import { PulseInbox } from "../components/sessions/PulseInbox";
import { useNeedsYou } from "./hooks/useNeedsYou";
import { HomeSections, useHomeSections } from "../components/home/HomeSections";

type Props = WorkspacePagesInput & {
  route: WorkspaceRoute;
  /** The Agents workspace's conversation: its open thread, or a new one. */
  conversation: Conversation;
  /** The IDE Agent panel's conversation (docs/desktop-2.0/module-3-ide/DESIGN.md §3). */
  panel: Conversation;
  parent?: Session;
  locale: Locale;
  labels: AppCopy;
  themePreference: ThemePreference;
  workspace: string;
  sessions: Session[];
  activeRunIds: ReadonlySet<string>;
  groups: SidebarGroup[];
  recentProjects: string[];
  /** Recent projects whose directory no longer exists; greyed and removable. */
  missingProjects: string[];
  onRemoveRecentProject: (path: string) => void;
  selectedSessionId: string;
  health?: Health;
  pressure: number;
  layout: LayoutPreference;
  sidebarDrawerOpen: boolean;
  inspectorOpen: boolean;
  inspectorTab: InspectorTab;
  settings: SettingsState;
  paletteOpen: boolean;
  /** The Agents conversation's runtime events; the panel's are `panelEvents`. */
  events: RuntimeEvent[];
  panelEvents: RuntimeEvent[];
  /** What the Agents inspector shows (DESIGN §8 of module 2), and that session's runtime events. */
  inspectorSubject: InspectorSubject;
  inspectorEvents: RuntimeEvent[];
  config: ConfigState;
  catalog: AgentCatalogController;
  trusting: boolean;
  configuredModels: ConfiguredModelOption[];
  maxSteps: number;
  policy: AgentPolicy;
  command: string;
  lspCommand: string;
  lspArgs: string;
  lspLanguage: string;
  lspStatus: LSPWorkspaceStatus;
  lspDiagnosticPath: string;
  lspDiagnostics: LSPDiagnostic[];
  busy: boolean;
  worktreeCleanupTarget: WorktreeCleanupTarget | null;
  error: string;
  notice: AppNotice | null;
  ompImport: OmpImportSheet;
  textareaRef: Ref<HTMLTextAreaElement>;
  panelTextareaRef: Ref<HTMLTextAreaElement>;
  workbenchState: WorkbenchState;
  projectSwitch: ProjectSwitchConfirm;
  onSetRoute: (route: WorkspaceRoute) => void;
  onLayoutChange: (layout: LayoutPreference) => void;
  onSidebarDrawerOpenChange: (open: boolean) => void;
  onInspectorOpenChange: (open: boolean) => void;
  onInspectorTabChange: (tab: InspectorTab) => void;
  onSettingsChange: (settings: SettingsState) => void;
  onPaletteOpenChange: (open: boolean) => void;
  onWorktreeCleanupTargetChange: (target: WorktreeCleanupTarget | null) => void;
  onWorktreeCleanupCompleted: (deletedSessionIds: string[]) => void;
  onNewTask: () => void;
  onNewPanelConversation: () => void;
  onAskAgent: () => boolean;
  onPickWorkspace: () => void;
  onOpenWorkspace: (path: string) => void;
  /** Creates the conversation program debugging hangs under (module-4-debug DESIGN §3.2); its id. */
  onCreateDebugConversation: () => Promise<string>;
  // onRenameSession, onPinSession, onArchiveSession, onUpdateSessions and onNotice: WorkspacePagesInput.
  onLocaleChange: (locale: Locale) => void;
  onThemePreferenceChange: (theme: ThemePreference) => void;
  onConfigChanged: () => void;
  onTrustWorkspace: () => void;
  onMigrateSubagentModel: () => void;
  onError: (message: string) => void;
  onClearError: () => void;
  onPolicyChange: (value: AgentPolicy) => void;
  onMaxStepsChange: (value: number) => void;
  onCommandChange: (value: string) => void;
  onLSPCommandChange: (value: string) => void;
  onLSPArgsChange: (value: string) => void;
  onLSPLanguageChange: (value: string) => void;
  onLSPDiagnosticPathChange: (value: string) => void;
  onRefreshLSPDiagnostics: () => void;
  onStartLSP: () => void;
  onStopLSP: () => void;
  onOpenSubagent: (sessionId: string) => void;
  /** Runs a shell command in a session's checkout (the inspector's subject). */
  onRunShell: (event: FormEvent<HTMLFormElement>, sessionId: string) => void;
  onDelegationChange: (sessionId: string, delegation: Delegation) => void;
};

export function WorkspaceView(props: Props) {
  const { route, conversation: c, labels, workspace, groups, settings, error } = props;
  const current = c.session;
  const openChecks = ["", current?.id].includes(props.workbenchState.agents.inspectorPin) ? () => { props.onInspectorTabChange("checks"); props.onInspectorOpenChange(true); } : undefined;
  // The Run pane is capped by the same agent the composer names (ADR-0009), so both agree.
  const selectedAgent = c.selectedAgent;

  // The window shell's actions, set while AppShell is mounted; the keymap and the rail drive the shell through it.
  const shell = useRef<ShellActions | null>(null);
  // The delivery tail's "Review in IDE": the IDE on the thread's checkout. While the IDE follows the
  // thread in front it already is; a pin elsewhere moves to this thread, since the user asked for it.
  const openThreadInIde = (sessionId: string) => {
    const { pinned } = workbench.getState().ide.tether;
    if (pinned !== null && pinned !== sessionId) workbench.dispatch({ type: "ideTether", pinned: sessionId });
    workbench.dispatch({ type: "setMode", mode: "ide" });
  };
  const ide = useIdeController({ workspace, workbenchState: props.workbenchState, onError: props.onError, onAskAgent: props.onAskAgent });
  const debug = useWorkspaceDebug({ workspace, workbenchState: props.workbenchState, ide, sessions: props.sessions, labels, onError: props.onError });
  const panel = usePanelDock(props.workbenchState.mode);
  const { navigate, openSessionsFolder, openSettings, closeSettings, openThread, openTimeline, paletteActions, recovery } = useWorkspaceCommands({ ...props, current, shell, ide, debug, panel });
  const plugins = usePluginCatalog({ enabled: Boolean(workspace), labels, onError: props.onError });
  const page = useWorkspacePages(props);
  const home = useHomeSections(props.sessions, props.activeRunIds);
  const needsYou = useNeedsYou(props.sessions, props.activeRunIds, props.policy, props.maxSteps);
  // The inbox opens a session, or the "Needs you" folder, in the Agents workspace: theirs (DESIGN §5).
  const inAgents = (go: () => void) => {
    workbench.dispatch({ type: "setMode", mode: "agents" });
    go();
  };
  const openProviders = () => openSettings("models");

  const overlays = (
    <WorkspaceLayers
      route={route}
      workbenchState={props.workbenchState}
      quickOpen={ide.quickOpen}
      projectSwitch={props.projectSwitch}
      settings={settings}
      paletteOpen={props.paletteOpen}
      paletteActions={paletteActions}
      groups={groups}
      error={error}
      notice={props.notice}
      recovery={recovery}
      labels={labels}
      locale={props.locale}
      themePreference={props.themePreference}
      workspace={workspace}
      config={props.config}
      trusting={props.trusting}
      health={props.health}
      plugins={plugins}
      agents={props.catalog}
      sessionId={current?.id || ""}
      runtime={c.runtime}
      ompImport={props.ompImport}
      worktreeCleanupTarget={props.worktreeCleanupTarget}
      onSettingsChange={props.onSettingsChange}
      onCloseSettings={closeSettings}
      onOpenSettings={openSettings}
      onReopenProject={() => props.onOpenWorkspace(workspace)}
      onLocaleChange={props.onLocaleChange}
      onThemePreferenceChange={props.onThemePreferenceChange}
      onTrust={props.onTrustWorkspace}
      onConfigChanged={props.onConfigChanged}
      onError={props.onError}
      onPaletteOpenChange={props.onPaletteOpenChange}
      onSetRoute={props.onSetRoute}
      onOpenThread={openThread}
      onWorktreeCleanupTargetChange={props.onWorktreeCleanupTargetChange}
      onWorktreeCleanupCompleted={(deletedSessionIds) => {
        page.onSessionsDeleted(deletedSessionIds);
        props.onWorktreeCleanupCompleted(deletedSessionIds);
      }}
      onClearError={props.onClearError}
      onDismissNotice={() => props.onNotice(null)}
    />
  );

  if (!workspace) {
    return (
      <WorkspaceWelcome
        labels={labels}
        recentProjects={props.recentProjects}
        missingProjects={props.missingProjects}
        onRemoveRecentProject={props.onRemoveRecentProject}
        busy={props.busy}
        onPickWorkspace={props.onPickWorkspace}
        onOpenWorkspace={props.onOpenWorkspace}
        overlays={overlays}
      />
    );
  }

  return (
    <WorkspaceChrome
      shell={shell}
      ide={ide}
      ideDebug={debug}
      panel={panel}
      debugLinks={{ onOpenConversation: openThread, onOpenSettings: () => openSettings("debug"), onReopenProject: () => props.onOpenWorkspace(workspace), onCreateConversation: props.onCreateDebugConversation, onOpenTimeline: openTimeline }}
      debugAgents={{ activeRunIds: props.activeRunIds, sessions: props.sessions }}
      pageSidebar={page.sidebar}
      route={route}
      current={current}
      parent={props.parent}
      runtime={c.runtime}
      locale={props.locale}
      labels={labels}
      workspace={workspace}
      groups={groups}
      recentProjects={props.recentProjects}
      missingProjects={props.missingProjects}
      onRemoveRecentProject={props.onRemoveRecentProject}
      selectedSessionId={props.selectedSessionId}
      plugins={plugins.catalog?.plugins ?? []}
      layout={props.layout}
      sidebarDrawerOpen={props.sidebarDrawerOpen}
      inspectorOpen={props.inspectorOpen}
      inspector={(
        <AgentsInspector
          {...props}
          modelRef={c.modelRef}
          frontRunning={c.running}
          onModelChange={c.selectModel}
          agentCeiling={selectedAgent ? { policy: selectedAgent.policy, label: agentName(selectedAgent, labels) } : undefined}
          configKey={props.config.globalDigest}
          onOpenProviders={openProviders}
        />
      )}
      agentPanel={(
        <AgentPanel
          chat={props.workbenchState.ide.chat}
          conversation={props.panel}
          groups={groups}
          sessions={props.sessions}
          activeRunIds={props.activeRunIds}
          workspace={workspace}
          locale={props.locale}
          labels={labels}
          config={props.config}
          trusting={props.trusting}
          policy={props.policy}
          events={props.panelEvents}
          textareaRef={props.panelTextareaRef}
          onTrustWorkspace={props.onTrustWorkspace}
          onPolicyChange={props.onPolicyChange}
          onPickWorkspace={props.onPickWorkspace}
          onOpenSettings={openSettings}
          onDelegationChange={props.onDelegationChange}
          onNew={props.onNewPanelConversation}
          onClosePanel={() => shell.current?.hideInspector()}
          onOpenInAgents={(sessionId) => inAgents(() => props.onSetRoute({ kind: "thread", sessionId }))}
        />
      )}
      settingsOpen={props.workspace ? route.kind === "settings" : settings.open}
      running={c.running}
      busy={props.busy}
      overlays={overlays}
      onSetRoute={props.onSetRoute}
      onNavigate={navigate}
      workbenchState={props.workbenchState}
      sessions={props.sessions}
      renderInbox={(request) => (
        <PulseInbox
          {...request}
          {...needsYou}
          workspace={workspace}
          labels={labels}
          locale={props.locale}
          onOpen={(sessionId) => inAgents(() => props.onSetRoute({ kind: "thread", sessionId }))}
          onShowAll={() => inAgents(() => openSessionsFolder("attention"))}
        />
      )}
      onLayoutChange={props.onLayoutChange}
      onSidebarDrawerOpenChange={props.onSidebarDrawerOpenChange}
      onInspectorOpenChange={props.onInspectorOpenChange}
      onOpenSettings={() => openSettings()}
      onOpenPalette={() => props.onPaletteOpenChange(true)}
      onNewTask={props.onNewTask}
      onOpenImport={(sourceId) => props.ompImport.openFor(sourceId)}
      onPickWorkspace={props.onPickWorkspace}
      onOpenWorkspace={props.onOpenWorkspace}
      onRenameSession={props.onRenameSession}
      onPinSession={props.onPinSession}
      onArchiveSession={props.onArchiveSession}
      onDeleteSession={(sessionId) => props.onWorktreeCleanupTargetChange({ mode: "delete", sessionId })}
      onCleanupWorktree={() => current && props.onWorktreeCleanupTargetChange({ mode: "remove", sessionId: current.id })}
      onCancelAgent={() => void c.cancel()}
      onStartAgent={() => void c.start()}
    >
      <WorkspaceRouteContent
        pageContent={page.content}
        homeSections={home && (
          <HomeSections
            model={home}
            workspace={workspace}
            labels={labels}
            locale={props.locale}
            onOpen={(sessionId) => props.onSetRoute({ kind: "thread", sessionId })}
            onShowFolder={openSessionsFolder}
            gates={needsYou.gates}
          />
        )}
        route={route}
        conversation={c}
        labels={labels}
        workspace={workspace}
        config={props.config}
        trusting={props.trusting}
        policy={props.policy}
        textareaRef={props.textareaRef}
        events={props.events}
        onTrustWorkspace={props.onTrustWorkspace}
        onPolicyChange={props.onPolicyChange}
        onPickWorkspace={props.onPickWorkspace}
        onOpenSettings={openSettings}
        onOpenSession={(sessionId) => props.onSetRoute({ kind: "thread", sessionId })}
        onDelegationChange={props.onDelegationChange}
        onOpenChecks={openChecks}
        onOpenChanges={(sessionId) => props.onSetRoute({ kind: "thread", sessionId, view: "changes" })}
        onOpenInIde={openThreadInIde}
      />
    </WorkspaceChrome>
  );
}
