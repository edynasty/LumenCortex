import { useRef, type FormEvent, type Ref } from "react";
import type { InspectorTab } from "../components/inspector/inspector-types";
import type { OmpImportSheet } from "./hooks/useWorkspaceController";
import type { RuntimeState, SidebarGroup } from "../components/sidebar/Sidebar";
import type { WorktreeCleanupTarget } from "../components/worktree/WorktreeCleanupDialog";
import { usePluginCatalog } from "../components/plugins/usePluginCatalog";
import { sessionRuntime } from "../lib/session-runtime";
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import type { LayoutPreference } from "../lib/layout-preference";
import type { ThemePreference } from "../lib/theme";
import type {
  AgentEffort, AgentPolicy, ConfigState, Delegation, Health, LSPDiagnostic, LSPStatus, Message,
  RuntimeEvent, RuntimeKind, Session, SessionCheckpoint, SessionRuntime,
  SubagentNode, WorkflowSummary,
} from "../types";
import type { AgentCatalogController } from "./hooks/useAgentCatalog";
import type { ConfiguredModelOption, ModelPickerOption } from "./model-selection";
import { agentName } from "./agent-catalog";
import { WorkspaceChrome } from "./WorkspaceChrome";
import { WorkspaceLayers } from "./WorkspaceLayers";
import { WorkspaceRouteContent } from "./WorkspaceRouteContent";
import { useWorkspacePages } from "./useWorkspacePages";
import { useWorkspaceCommands, type SettingsState } from "./useWorkspaceCommands";
import type { WorkspaceRoute } from "./workspace-route";
import type { WorkbenchState } from "../workbench/store/types";
import type { ProjectSwitchConfirm } from "./hooks/useProjectSwitch";
import type { ShellActions } from "../components/app-shell/AppShell";
import { WorkspaceWelcome } from "./WorkspaceWelcome";

type Props = {
  route: WorkspaceRoute;
  current?: Session;
  parent?: Session;
  runtime: SessionRuntime;
  locale: Locale;
  labels: AppCopy;
  themePreference: ThemePreference;
  workspace: string;
  sessions: Session[];
  groups: SidebarGroup[];
  recentProjects: string[];
  /** Recent projects whose directory no longer exists; greyed and removable. */
  missingProjects: string[];
  onRemoveRecentProject: (path: string) => void;
  selectedSessionId: string;
  runtimeState: RuntimeState;
  health?: Health;
  pressure: number;
  layout: LayoutPreference;
  sidebarDrawerOpen: boolean;
  inspectorOpen: boolean;
  inspectorTab: InspectorTab;
  settings: SettingsState;
  paletteOpen: boolean;
  events: RuntimeEvent[];
  config: ConfigState;
  agents: AgentCatalogController;
  trusting: boolean;
  modelRef: string;
  configuredModels: ConfiguredModelOption[];
  pickerModels: ModelPickerOption[];
  recentModelRefs: string[];
  effort?: AgentEffort;
  effortOptions: string[];
  maxSteps: number;
  contextPaths: string[];
  policy: AgentPolicy;
  runtimeKind: RuntimeKind;
  command: string;
  lspCommand: string;
  lspArgs: string;
  lspLanguage: string;
  lspStatus: LSPStatus;
  lspDiagnosticPath: string;
  lspDiagnostics: LSPDiagnostic[];
  messages: Message[];
  messageAtLatest: boolean;
  messageLoadingOlder: boolean;
  running: boolean;
  busy: boolean;
  goal: string;
  workflowSummary: WorkflowSummary | null;
  subagents: SubagentNode[];
  checkpoints: SessionCheckpoint[];
  worktreeCleanupTarget: WorktreeCleanupTarget | null;
  error: string;
  ompImport: OmpImportSheet;
  textareaRef: Ref<HTMLTextAreaElement>;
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
  onPickWorkspace: () => void;
  onOpenWorkspace: (path: string) => void;
  onRenameSession: (sessionId: string, title: string) => void;
  onPinSession: (sessionId: string, pinned: boolean) => void;
  onArchiveSession: (sessionId: string, archived: boolean) => void;
  onLocaleChange: (locale: Locale) => void;
  onThemePreferenceChange: (theme: ThemePreference) => void;
  onConfigChanged: () => void;
  onTrustWorkspace: () => void;
  onMigrateSubagentModel: () => void;
  onModelChange: (value: string) => void;
  onEffortChange: (effort: AgentEffort | undefined) => void;
  onError: (message: string) => void;
  onClearError: () => void;
  onPolicyChange: (value: AgentPolicy) => void;
  onRuntimeChange: (value: RuntimeKind) => void;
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
  onRunShell: (event: FormEvent<HTMLFormElement>) => void;
  onGoalChange: (value: string) => void;
  onPickContextFiles: () => void;
  onPickContextFolder: () => void;
  onRemoveContextPath: (path: string) => void;
  onApproveGate: (gateId: string) => void;
  onLoadOlderMessages: () => void;
  onJumpToLatest: () => void;
  onCancelAgent: () => void;
  onRetry: () => void;
  onStartAgent: () => void;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
  onSendReviewInstruction: (path: string, instruction: string) => Promise<void>;
  onRefreshThread: (sessionId: string) => Promise<void>;
  onDelegationChange: (sessionId: string, delegation: Delegation) => void;
};

export function WorkspaceView(props: Props) {
  const { route, current, labels, workspace, groups, settings, error } = props;
  // The Run pane is capped by the same agent the composer names (ADR-0009), so both agree.
  const selectedAgent = props.agents.selected;

  // The window shell's actions, set while AppShell is mounted; the keymap and the rail drive the shell through it.
  const shell = useRef<ShellActions | null>(null);
  const { navigate, openSettings, closeSettings, paletteActions, recovery } = useWorkspaceCommands({ ...props, shell });
  const plugins = usePluginCatalog({ enabled: Boolean(workspace), labels, onError: props.onError });
  const page = useWorkspacePages({
    ...props,
    plugins,
    onOpenImport: (sourceId) => props.ompImport.openFor(sourceId),
    onOpenPluginSettings: () => openSettings("plugins"),
  });

  const overlays = (
    <WorkspaceLayers
      route={route}
      projectSwitch={props.projectSwitch}
      settings={settings}
      paletteOpen={props.paletteOpen}
      paletteActions={paletteActions}
      groups={groups}
      error={error}
      recovery={recovery}
      labels={labels}
      locale={props.locale}
      themePreference={props.themePreference}
      workspace={workspace}
      config={props.config}
      trusting={props.trusting}
      health={props.health}
      plugins={plugins}
      sessionId={current?.id || ""}
      runtime={props.runtime}
      ompImport={props.ompImport}
      worktreeCleanupTarget={props.worktreeCleanupTarget}
      onSettingsChange={props.onSettingsChange}
      onCloseSettings={closeSettings}
      onOpenSettings={openSettings}
      onLocaleChange={props.onLocaleChange}
      onThemePreferenceChange={props.onThemePreferenceChange}
      onTrust={props.onTrustWorkspace}
      onConfigChanged={props.onConfigChanged}
      onError={props.onError}
      onPaletteOpenChange={props.onPaletteOpenChange}
      onSetRoute={props.onSetRoute}
      onWorktreeCleanupTargetChange={props.onWorktreeCleanupTargetChange}
      onWorktreeCleanupCompleted={props.onWorktreeCleanupCompleted}
      onClearError={props.onClearError}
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
        online={props.runtimeState !== "offline"}
        onPickWorkspace={props.onPickWorkspace}
        onOpenWorkspace={props.onOpenWorkspace}
        overlays={overlays}
      />
    );
  }


  return (
    <WorkspaceChrome
      shell={shell}
      pageSidebar={page.sidebar}
      route={route}
      current={current}
      parent={props.parent}
      runtime={props.runtime}
      locale={props.locale}
      labels={labels}
      workspace={workspace}
      groups={groups}
      recentProjects={props.recentProjects}
      missingProjects={props.missingProjects}
      onRemoveRecentProject={props.onRemoveRecentProject}
      selectedSessionId={props.selectedSessionId}
      plugins={plugins.catalog?.plugins ?? []}
      health={props.health}
      pressure={props.pressure}
      layout={props.layout}
      sidebarDrawerOpen={props.sidebarDrawerOpen}
      inspectorOpen={props.inspectorOpen}
      inspectorTab={props.inspectorTab}
      settingsOpen={props.workspace ? route.kind === "settings" : settings.open}
      events={props.events}
      modelRef={props.modelRef}
      configuredModels={props.configuredModels}
      policy={props.policy}
      agentCeiling={selectedAgent ? { policy: selectedAgent.policy, label: agentName(selectedAgent, labels) } : undefined}
      maxSteps={props.maxSteps}
      command={props.command}
      lspCommand={props.lspCommand}
      lspArgs={props.lspArgs}
      lspLanguage={props.lspLanguage}
      lspStatus={props.lspStatus}
      lspDiagnosticPath={props.lspDiagnosticPath}
      lspDiagnostics={props.lspDiagnostics}
      subagents={props.subagents}
      checkpoints={props.checkpoints}
      running={props.running}
      busy={props.busy}
      configKey={props.config.globalDigest}
      trusting={props.trusting}
      overlays={overlays}
      onSetRoute={props.onSetRoute}
      onNavigate={navigate}
      workbenchState={props.workbenchState}
      sessions={props.sessions}
      onLayoutChange={props.onLayoutChange}
      onSidebarDrawerOpenChange={props.onSidebarDrawerOpenChange}
      onInspectorOpenChange={props.onInspectorOpenChange}
      onInspectorTabChange={props.onInspectorTabChange}
      onOpenSettings={() => openSettings()}
      onOpenProviders={() => openSettings("models")}
      onOpenPalette={() => props.onPaletteOpenChange(true)}
      onNewTask={props.onNewTask}
      onOpenImport={(sourceId) => props.ompImport.openFor(sourceId)}
      onPickWorkspace={props.onPickWorkspace}
      onOpenWorkspace={props.onOpenWorkspace}
      onRenameSession={props.onRenameSession}
      onPinSession={props.onPinSession}
      onArchiveSession={props.onArchiveSession}
      onDeleteSession={(sessionId) => props.onWorktreeCleanupTargetChange({ mode: "delete", sessionId })}
      onModelChange={props.onModelChange}
      onPolicyChange={props.onPolicyChange}
      onMaxStepsChange={props.onMaxStepsChange}
      onCommandChange={props.onCommandChange}
      onLSPCommandChange={props.onLSPCommandChange}
      onLSPArgsChange={props.onLSPArgsChange}
      onLSPLanguageChange={props.onLSPLanguageChange}
      onLSPDiagnosticPathChange={props.onLSPDiagnosticPathChange}
      onRefreshLSPDiagnostics={props.onRefreshLSPDiagnostics}
      onStartLSP={props.onStartLSP}
      onStopLSP={props.onStopLSP}
      onOpenSubagent={props.onOpenSubagent}
      onRunShell={props.onRunShell}
      onTrustWorkspace={props.onTrustWorkspace}
      onCleanupWorktree={() => current && props.onWorktreeCleanupTargetChange({ mode: "remove", sessionId: current.id })}
      onCancelAgent={props.onCancelAgent}
      onStartAgent={props.onStartAgent}
    >
      <WorkspaceRouteContent
        pageContent={page.content}
        route={route}
        current={current}
        runtime={props.runtime}
        labels={labels}
        workspace={workspace}
        config={props.config}
        agents={props.agents}
        trusting={props.trusting}
        modelRef={props.modelRef}
        pickerModels={props.pickerModels}
        recentModelRefs={props.recentModelRefs}
        agent={props.agents.composerAgent}
        effort={props.effort}
        effortOptions={props.effortOptions}
        contextPaths={props.contextPaths}
        policy={props.policy}
        runtimeKind={props.runtimeKind}
        goal={props.goal}
        busy={props.busy}
        messages={props.messages}
        messageAtLatest={props.messageAtLatest}
        messageLoadingOlder={props.messageLoadingOlder}
        running={props.running}
        workflowSummary={props.workflowSummary}
        subagents={props.subagents}
        textareaRef={props.textareaRef}
        onTrustWorkspace={props.onTrustWorkspace}
        onModelChange={props.onModelChange}
        onEffortChange={props.onEffortChange}
        onGoalChange={props.onGoalChange}
        onPickContextFiles={props.onPickContextFiles}
        onPickContextFolder={props.onPickContextFolder}
        onRemoveContextPath={props.onRemoveContextPath}
        onPolicyChange={props.onPolicyChange}
        onRuntimeChange={props.onRuntimeChange}
        onPickWorkspace={props.onPickWorkspace}
        onOpenProviders={() => openSettings("models")}
        onApproveGate={props.onApproveGate}
        onLoadOlderMessages={props.onLoadOlderMessages}
        onJumpToLatest={props.onJumpToLatest}
        onCancel={props.onCancelAgent}
        onRetry={props.onRetry}
        onSubmit={props.onSubmit}
        onSendReviewInstruction={props.onSendReviewInstruction}
        events={props.events}
        onRefreshThread={props.onRefreshThread}
        onOpenSession={(sessionId) => props.onSetRoute({ kind: "thread", sessionId })}
        onDelegationChange={props.onDelegationChange}
      />
    </WorkspaceChrome>
  );
}
