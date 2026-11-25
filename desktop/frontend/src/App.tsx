import { useEffect, useMemo, useRef, useState } from "react";
import type { InspectorTab } from "./components/inspector/inspector-types";
import { WorkspaceView } from "./app/WorkspaceView";
import type { SettingsState } from "./app/useWorkspaceCommands";
import { buildAgentConfig } from "./app/agent-config";
import { useAgentActions } from "./app/hooks/useAgentActions";
import { useContextAttachments } from "./app/hooks/useContextAttachments";
import { useLSPController } from "./app/hooks/useLSPController";
import { useRuntimeEvents } from "./app/hooks/useRuntimeEvents";
import { useSessionMaintenanceActions } from "./app/hooks/useSessionMaintenanceActions";
import { useSessionRuntimeState } from "./app/hooks/useSessionRuntimeState";
import { useProjectSwitch } from "./app/hooks/useProjectSwitch";
import { useComposerDraft } from "./app/hooks/useComposerDraft";
import { closeSessionTabs, useWorkbenchRoute } from "./app/hooks/useWorkbenchRoute";
import { useOmpImportSheet, useWorkspaceController } from "./app/hooks/useWorkspaceController";
import { executableModels, modelOptions } from "./app/model-selection";
import { useComposerPreferences } from "./app/hooks/useComposerPreferences";
import { useComposerAgents } from "./app/hooks/useComposerAgents";
import { useComposerModelControls } from "./app/hooks/useComposerModelControls";
import { buildSidebarGroups } from "./app/presentation-model";
import { bridge } from "./lib/bridge";
import { copy, initialLocale, type Locale } from "./lib/i18n/app-copy";
import { sessionRuntime } from "./lib/session-runtime";
import { sessionUI } from "./lib/session-ui";
import { useThemePreference } from "./lib/theme";
import { useLayoutPreference } from "./lib/layout-preference";
import type { AgentEffort, RuntimeKind } from "./types";
import type { WorktreeCleanupTarget } from "./components/worktree/WorktreeCleanupDialog";

export default function App() {
  const [locale, setLocale] = useState<Locale>(initialLocale);
  const [themePreference, setThemePreference] = useThemePreference();
  const [layout, setLayout] = useLayoutPreference();
  const t = copy[locale];
  const [runtimeKind, setRuntimeKind] = useState<RuntimeKind>("local");
  const [maxSteps, setMaxSteps] = useState(24);
  const [command, setCommand] = useState("git status --short");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const {
    state,
    setState,
    recentProjects, missingProjects, removeRecentProject,
    config,
    refreshConfig,
    trustWorkspace,
    migrateSubagentModel,
    trusting,
    opening,
    pickWorkspace: pickWorkspaceState,
    openWorkspace: openWorkspaceState,
  } = useWorkspaceController({ setError });
  // The switch resets the project's per-window state; a running thread asks first (useProjectSwitch).
  const projectSwitch = useProjectSwitch({
    activeRuns: state.activeRuns.length,
    countActiveRuns: () => bridge.state().then((current) => current.activeRuns.length),
    pick: pickWorkspaceState,
    open: openWorkspaceState,
    onSwitched: () => {
      resetModelChoice();
      resetSessionRuntime();
      clearContextPaths();
      setRuntimeKind("local");
      clearEvents();
      setInspectorOpen(false);
      setSidebarDrawerOpen(false);
    },
  });
  const { route, setRoute, selectedSessionId: selected, workbenchState } = useWorkbenchRoute({ workspace: state.workspace, sessions: state.sessions });
  const [goal, setGoal] = useComposerDraft(selected);

  const {
    paths: contextPaths, pickFiles: pickContextFiles, pickDirectory: pickContextDirectory,
    remove: removeContextPath, clear: clearContextPaths,
  } = useContextAttachments({
    workspace: state.workspace,
    setError,
  });

  const {
    messages, atLatest: messageAtLatest, loadingOlder: messageLoadingOlder, workflowSummary,
    subagents, checkpoints, refreshCurrent, loadOlder: loadOlderMessages,
    jumpToLatest: jumpToLatestMessages, handleRuntimeEvent: handleSessionRuntimeEvent,
    reset: resetSessionRuntime, replaceWorkflowSummary,
  } = useSessionRuntimeState({
    selectedSessionId: selected,
    setWorkspaceState: setState,
    setError,
  });

  const {
    command: lspCommand,
    setCommand: setLSPCommand,
    args: lspArgs,
    setArgs: setLSPArgs,
    language: lspLanguage,
    setLanguage: setLSPLanguage,
    status: lspStatus,
    diagnosticPath: lspDiagnosticPath,
    setDiagnosticPath: setLSPDiagnosticPath,
    diagnostics: lspDiagnostics,
    refreshStatus: refreshLSPStatus,
    start: startLSP,
    stop: stopLSP,
    refreshDiagnostics: refreshLSPDiagnostics,
  } = useLSPController({
    workspace: state.workspace,
    selectedSessionId: selected,
    busy,
    setBusy,
    setError,
  });

  const { events, clearEvents } = useRuntimeEvents({
    selectedSessionId: selected,
    setWorkspaceState: setState,
    refreshLSPStatus,
    handleSessionRuntimeEvent,
  });

  const [sidebarDrawerOpen, setSidebarDrawerOpen] = useState(false);
  const [settings, setSettings] = useState<SettingsState>({ open: false, pane: "general", mounted: false });
  const [paletteOpen, setPaletteOpen] = useState(false); // command palette
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [inspectorTab, setInspectorTab] = useState<InspectorTab>("task");
  const [worktreeCleanupTarget, setWorktreeCleanupTarget] = useState<WorktreeCleanupTarget | null>(null);
  const composerRef = useRef<HTMLTextAreaElement | null>(null);
  const ompImport = useOmpImportSheet({ workspace: state.workspace, setWorkspaceState: setState, setError, resetSessionRuntime, setRoute });

  useEffect(() => {
    localStorage.setItem("lcx-locale", locale);
    // Screen readers, CJK glyph selection and `:lang()` rules read the document language.
    document.documentElement.lang = locale;
  }, [locale]);

  const current = useMemo(() => state.sessions.find((session) => session.id === selected), [state.sessions, selected]);
  const parent = useMemo(() => {
    const parentId = current ? sessionUI(current).parentSessionId : undefined;
    return parentId ? state.sessions.find((session) => session.id === parentId) : undefined;
  }, [current, state.sessions]);
  const activeRunIds = useMemo(() => new Set(state.activeRuns.map((run) => run.sessionId)), [state.activeRuns]);
  const running = selected ? activeRunIds.has(selected) : false;
  const currentRuntime = useMemo(
    () => current ? sessionRuntime(current, state.workspace) : { kind: "local" as const, path: state.workspace },
    [current, state.workspace]
  );
  const health = state.health;
  const pressure = health && health.budget.softBytes > 0 ? Math.min(100, (health.usedBytes / health.budget.softBytes) * 100) : 0;
  const selectedEvents = useMemo(
    () => events.filter((event) => !selected || !event.sessionId || event.sessionId === selected),
    [events, selected]
  );
  const configuredModels = useMemo(() => modelOptions(config), [config]);
  const { policy, setPolicy, rememberModel, usableModel } = useComposerPreferences(config.models);
  const { agents, modelRef, selectModel, resetModelChoice, agentModelRef } = useComposerAgents({
    config, session: current, sessionId: selected || "", preferred: usableModel, workspace: state.workspace,
  });
  // Picker options, effort support and the bounded recent list for the composer.
  const { pickerModels, effortOptions, effectiveEffort, recentModelRefs, selectModelFromPicker, setEffort } =
    useComposerModelControls({ config, session: current, labels: t, selectModel, modelRef, onModelChosen: rememberModel });
  const sessionGroups = useMemo(() => buildSidebarGroups({
    sessions: state.sessions,
    activeRunIds,
    workspace: state.workspace,
    // The app copy carries every status and group label the sidebar needs.
    labels: t,
  }), [activeRunIds, state.sessions, state.workspace, t]);

  const {
    startAgent,
    submitTask,
    cancelAgent,
    approveGate,
    retryCurrent,
    sendReviewInstruction,
  } = useAgentActions({
    selectedSessionId: selected,
    currentSession: current,
    route,
    running,
    busy,
    workspace: state.workspace,
    goal,
    contextPaths,
    runtimeKind,
    contextLabel: t.followUpContext,
    // The turn names the agent and carries the user's grant; a child keeps Core's pin, so none is sent.
    getAgentConfig: () => buildAgentConfig(agentModelRef(), policy, maxSteps,
      current ? sessionUI(current).delegation : "none", agents.composerAgent.locked ? undefined : agents.agentId, effectiveEffort),
    setWorkspaceState: setState,
    setRoute,
    setGoal,
    clearContextPaths,
    setRuntimeKind,
    setBusy,
    setError,
    setInspectorOpen,
    refreshCurrent,
    resetSessionRuntime,
    replaceWorkflowSummary,
  });

  const {
    runShell,
    completeWorktreeCleanup,
    updateSessionUI,
  } = useSessionMaintenanceActions({
    selectedSessionId: selected,
    busy,
    command,
    setWorkspaceState: setState,
    closeSessionTabs,
    setBusy,
    setError,
    setWorktreeCleanupTarget,
    refreshCurrent,
    resetSessionRuntime,
  });

  function newTask() {
    resetModelChoice();
    setRoute({ kind: "new-task" });
    resetSessionRuntime();
    clearContextPaths();
    setRuntimeKind("local");
    setInspectorOpen(false);
    setSidebarDrawerOpen(false);
    window.setTimeout(() => composerRef.current?.focus(), 0);
  }

  return (
    <WorkspaceView
      route={route}
      workbenchState={workbenchState}
      current={current}
      parent={parent}
      runtime={currentRuntime}
      locale={locale}
      labels={t}
      themePreference={themePreference}
      workspace={state.workspace}
      sessions={state.sessions}
      groups={sessionGroups}
      recentProjects={recentProjects}
      missingProjects={missingProjects} onRemoveRecentProject={removeRecentProject}
      selectedSessionId={selected}
      health={health}
      pressure={pressure}
      layout={layout}
      sidebarDrawerOpen={sidebarDrawerOpen}
      inspectorOpen={inspectorOpen}
      inspectorTab={inspectorTab}
      settings={settings}
      paletteOpen={paletteOpen}
      events={selectedEvents}
      config={config}
      agents={agents}
      trusting={trusting}
      modelRef={modelRef}
      configuredModels={configuredModels}
      pickerModels={pickerModels}
      recentModelRefs={recentModelRefs}
      effort={effectiveEffort}
      effortOptions={effortOptions}
      contextPaths={contextPaths}
      policy={policy}
      runtimeKind={runtimeKind}
      maxSteps={maxSteps}
      command={command}
      lspCommand={lspCommand}
      lspArgs={lspArgs}
      lspLanguage={lspLanguage}
      lspStatus={lspStatus}
      lspDiagnosticPath={lspDiagnosticPath}
      lspDiagnostics={lspDiagnostics}
      messages={messages}
      messageAtLatest={messageAtLatest}
      messageLoadingOlder={messageLoadingOlder}
      running={running}
      busy={busy || opening}
      goal={goal}
      workflowSummary={workflowSummary}
      subagents={subagents}
      checkpoints={checkpoints}
      worktreeCleanupTarget={worktreeCleanupTarget}
      error={error}
      ompImport={ompImport}
      textareaRef={composerRef}
      onSetRoute={setRoute}
      onLayoutChange={setLayout}
      onSidebarDrawerOpenChange={setSidebarDrawerOpen}
      onSettingsChange={setSettings}
      onPaletteOpenChange={setPaletteOpen}
      onInspectorOpenChange={setInspectorOpen}
      onInspectorTabChange={setInspectorTab}
      onWorktreeCleanupTargetChange={setWorktreeCleanupTarget}
      onWorktreeCleanupCompleted={(deletedSessionIds) => void completeWorktreeCleanup(deletedSessionIds)}
      onNewTask={newTask}
      onPickWorkspace={projectSwitch.pickWorkspace}
      onOpenWorkspace={projectSwitch.openWorkspace}
      projectSwitch={projectSwitch.confirm}
      onRenameSession={(sessionId, title) => void updateSessionUI(sessionId, { title })}
      onPinSession={(sessionId, pinned) => void updateSessionUI(sessionId, { pinned })}
      onArchiveSession={(sessionId, archived) => void updateSessionUI(sessionId, { archived })}
      onLocaleChange={setLocale}
      onThemePreferenceChange={setThemePreference}
      onConfigChanged={() => { void refreshConfig(); void agents.reload().catch(() => undefined); }}
      onTrustWorkspace={() => void trustWorkspace().then(() => agents.reload()).catch(() => undefined)}
      onMigrateSubagentModel={() => void migrateSubagentModel().then(() => agents.reload()).catch(() => undefined)}
      onModelChange={selectModelFromPicker}
      onEffortChange={setEffort}
      onError={setError}
      onClearError={() => setError("")}
      onPolicyChange={setPolicy}
      onRuntimeChange={setRuntimeKind}
      onMaxStepsChange={setMaxSteps}
      onCommandChange={setCommand}
      onLSPCommandChange={setLSPCommand}
      onLSPArgsChange={setLSPArgs}
      onLSPLanguageChange={setLSPLanguage}
      onLSPDiagnosticPathChange={setLSPDiagnosticPath}
      onRefreshLSPDiagnostics={() => void refreshLSPDiagnostics()}
      onStartLSP={() => void startLSP()}
      onStopLSP={() => void stopLSP()}
      onOpenSubagent={(sessionId) => {
        setRoute({ kind: "thread", sessionId });
        setInspectorOpen(true);
        setInspectorTab("run");
      }}
      onRunShell={runShell}
      onGoalChange={setGoal}
      onPickContextFiles={pickContextFiles}
      onPickContextFolder={pickContextDirectory}
      onRemoveContextPath={removeContextPath}
      onApproveGate={approveGate}
      onLoadOlderMessages={loadOlderMessages}
      onJumpToLatest={jumpToLatestMessages}
      onCancelAgent={() => void cancelAgent()}
      onRetry={() => void retryCurrent()}
      onStartAgent={() => void startAgent()}
      onSubmit={submitTask}
      onSendReviewInstruction={sendReviewInstruction}
      onRefreshThread={refreshCurrent}
      onDelegationChange={(sessionId, delegation) => void updateSessionUI(sessionId, { delegation })}
    />
  );
}
