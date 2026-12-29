import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { InspectorTab } from "./components/inspector/inspector-types";
import { WorkspaceView } from "./app/WorkspaceView";
import type { AppNotice } from "./app/NoticeToast";
import type { SettingsState } from "./app/useWorkspaceCommands";
import { useAgentCatalog } from "./app/hooks/useAgentCatalog";
import { useProjectTrust } from "./app/hooks/useProjectTrust";
import { useConversation } from "./app/hooks/useConversation";
import { useLSPController } from "./app/hooks/useLSPController";
import { useStorageHealth } from "./app/hooks/useStorageHealth";
import { eventsOf, useRuntimeEvents } from "./app/hooks/useRuntimeEvents";
import { useInspectorSubject } from "./app/hooks/useInspectorSubject";
import { useSessionMaintenanceActions } from "./app/hooks/useSessionMaintenanceActions";
import { useIsland } from "./app/hooks/useIsland";
import { useNoProjectDirectory, useProjects, type Arrival } from "./app/hooks/useProjects";
import { INSPECTOR_DOCK_MIN } from "./components/app-shell/AppShell";
import { useComposerDrafts } from "./app/hooks/useComposerDraft";
import { closeSessionTabs, useWorkbenchRoute } from "./app/hooks/useWorkbenchRoute";
import { currentWorkspaceGeneration, useOmpImportSheet, useWorkspaceController } from "./app/hooks/useWorkspaceController";
import type { Auxiliary } from "./app/inspector-specs";
import type { WorkspaceRoute } from "./app/workspace-route";
import { modelOptions } from "./app/model-selection";
import { useComposerPreferences } from "./app/hooks/useComposerPreferences";
import { createDebugConversation } from "./app/hooks/debug-conversation";
import { buildThreadGroups } from "./app/presentation-model";
import { bridge } from "./lib/bridge";
import { copy, initialLocale, type Locale } from "./lib/i18n/app-copy";
import { sessionUI } from "./lib/session-ui";
import type { ListedThread } from "./lib/projects";
import { useThemePreference } from "./lib/theme";
import { useLayoutPreference } from "./lib/layout-preference";
import type { RuntimeEvent } from "./types";
import type { WorktreeCleanupTarget } from "./components/worktree/WorktreeCleanupDialog";
import { workbench } from "./workbench/store/store";
import { useComposerTargets } from "./app/hooks/useComposerTargets";
import { pruneComposerQuotes, useComposerQuotes } from "./app/hooks/useEditorSelectionQuotes";
import { useContextGraphOwner } from "./lib/context-graph-store";

const PANEL_NEW_DRAFT = "panel:new";
export default function App() {
  const [locale, setLocale] = useState<Locale>(initialLocale);
  const [themePreference, setThemePreference] = useThemePreference();
  const [layout, setLayout] = useLayoutPreference();
  const t = copy[locale];
  const [maxSteps, setMaxSteps] = useState(24);
  const [command, setCommand] = useState("git status --short");
  const [busy, setBusy] = useState(false);
  // The IDE Agent panel's own in-flight flag: a turn sent there does not lock the Agents composer.
  const [panelBusy, setPanelBusy] = useState(false);
  const [error, setError] = useState("");
  // What a batch did, with its Undo (module-2-agents DESIGN §3.8). App-level: it outlives a page switch.
  const [notice, setNotice] = useState<AppNotice | null>(null);

  const {
    state, liveRevision, setState,
    recentProjects, missingProjects, removeRecentProject,
    config, configError, refreshConfig, refreshAfterRestart,
    trustWorkspace, trusting, opening,
    pickWorkspace,
    openWorkspace,
  } = useWorkspaceController({ setError, activationWarning: t.schedulerActivationUnknown });
  useContextGraphOwner(state.workspace, state.workspaceGeneration); // DT07-AUDIT-F01: graphs belong to one owner
  const arrival = useRef<Arrival | null>(null);
  const { route, setRoute, selectedSessionId: selected, workbenchState } = useWorkbenchRoute({ workspace: state.workspace, sessions: state.sessions, arrival });
  const chat = workbenchState.ide.chat;

  const [sidebarDrawerOpen, setSidebarDrawerOpen] = useState(false);
  const [settings, setSettings] = useState<SettingsState>({ open: false, pane: "general", mounted: false });
  const [paletteOpen, setPaletteOpen] = useState(false); // command palette
  const [auxiliary, setAuxiliary] = useState<Auxiliary>({ view: "inspector", open: false });
  const [inspectorTab, setInspectorTab] = useState<InspectorTab>("task");
  const [worktreeCleanupTarget, setWorktreeCleanupTarget] = useState<WorktreeCleanupTarget | null>(null);

  const directory = useNoProjectDirectory(setError);
  const drafts = useComposerDrafts();
  const quoteStore = useComposerQuotes();
  // Quotes live as long as their project and thread (CP-F03): another project's leave when the window
  // opens a different one, a deleted or archived thread's leave with it.
  const pruneQuotes = quoteStore.update;
  useEffect(() => {
    const live = new Set(state.sessions.map((session) => session.id));
    pruneQuotes((map) => pruneComposerQuotes(map, state.workspace, (key) => key === "" || key === PANEL_NEW_DRAFT || live.has(key)));
  }, [pruneQuotes, state.workspace, state.sessions]);
  const catalog = useAgentCatalog({ workspace: state.workspace });
  const projectTrust = useProjectTrust({ trustWorkspace, reloadAgents: catalog.reload, setError });
  const { policy, setPolicy, rememberModel, usableModel } = useComposerPreferences(config.models);
  const activeRunIds = useMemo(() => new Set(state.activeRuns.map((run) => run.sessionId)), [state.activeRuns]);
  const shared = {
    workspace: state.workspace,
    workspaceOpening: opening || directory === null,
    noProject: state.workspace === directory,
    workspaceGeneration: state.workspaceGeneration ?? 0,
    sessions: state.sessions,
    activeRunIds,
    activeRuns: state.activeRuns,
    config,
    catalog,
    drafts,
    quoteStore,
    policy,
    preferredModel: usableModel,
    rememberModel,
    maxSteps,
    labels: t,
    setWorkspaceState: setState,
    setError,
    onNotice: setNotice,
  };
  // The Agents workspace's conversation: the thread its active tab shows, or a new one.
  const conversation = useConversation({
    ...shared,
    sessionId: selected,
    newDraftKey: "",
    busy,
    setBusy,
    onCreated: (sessionId) => setRoute({ kind: "thread", sessionId }),
    onReviewSent: (sessionId) => setRoute({ kind: "thread", sessionId }),
  });
  // The IDE Agent panel's conversation: the one in front among its tabs, or a new one.
  const panel = useConversation({
    ...shared,
    sessionId: chat.active,
    newDraftKey: PANEL_NEW_DRAFT,
    busy: panelBusy,
    setBusy: setPanelBusy,
    onCreated: (sessionId) => workbench.dispatch({ type: "chatOpen", sessionId }),
    onReviewSent: (sessionId) => workbench.dispatch({ type: "chatOpen", sessionId }),
  });
  // What the Agents inspector shows: the pinned session, else the one in front (module-2-agents DESIGN §8).
  const subject = useInspectorSubject({ pin: workbenchState.agents.inspectorPin, frontSessionId: selected, sessions: state.sessions, front: conversation });
  const ompImport = useOmpImportSheet({ workspace: state.workspace, setWorkspaceState: setState, setError, resetSessionRuntime: conversation.resetData, setRoute });

  const {
    command: lspCommand, setCommand: setLSPCommand, args: lspArgs, setArgs: setLSPArgs,
    language: lspLanguage, setLanguage: setLSPLanguage, status: lspStatus,
    diagnosticPath: lspDiagnosticPath, setDiagnosticPath: setLSPDiagnosticPath,
    diagnostics: lspDiagnostics, diagnosticsState: lspDiagnosticsState,
    refreshStatus: refreshLSPStatus, start: startLSP, stop: stopLSP,
    refreshDiagnostics: refreshLSPDiagnostics,
  } = useLSPController({ workspace: state.workspace, selectedSessionId: selected, busy, setBusy, setError });

  // Both conversations hear every event; each keeps what is about its own thread. So does the inspector's subject.
  const agentsEvent = conversation.handleRuntimeEvent;
  const panelEvent = panel.handleRuntimeEvent;
  const subjectEvent = subject.handleRuntimeEvent;
  const handleSessionRuntimeEvent = useCallback((event: RuntimeEvent) => {
    agentsEvent(event);
    panelEvent(event);
    subjectEvent(event);
  }, [agentsEvent, panelEvent, subjectEvent]);
  const { events, clearEvents } = useRuntimeEvents({
    selectedSessionId: selected,
    workspaceGeneration: state.workspaceGeneration ?? 0,
    setWorkspaceState: setState,
    refreshLSPStatus,
    handleSessionRuntimeEvent,
  });

  useEffect(() => {
    localStorage.setItem("lcx-locale", locale);
    // Screen readers, CJK glyph selection and `:lang()` rules read the document language.
    document.documentElement.lang = locale;
  }, [locale]);

  const current = conversation.session;
  const parent = useMemo(() => {
    const parentId = current ? sessionUI(current).parentSessionId : undefined;
    return parentId ? state.sessions.find((session) => session.id === parentId) : undefined;
  }, [current, state.sessions]);
  const health = useStorageHealth(state);
  const pressure = health && health.budget.softBytes > 0 ? Math.min(100, (health.usedBytes / health.budget.softBytes) * 100) : 0;
  const selectedEvents = useMemo(() => eventsOf(events, selected), [events, selected]);
  const panelEvents = useMemo(() => eventsOf(events, chat.active), [events, chat.active]);
  const subjectEvents = useMemo(() => eventsOf(events, subject.sessionId), [events, subject.sessionId]);
  const configuredModels = useMemo(() => modelOptions(config), [config]);
  const sessionGroups = useMemo(() => buildThreadGroups({
    sessions: state.sessions,
    activeRunIds,
    workspace: state.workspace,
    // The app copy carries every status and group label the sidebar needs.
    labels: t,
  }), [activeRunIds, state.sessions, state.workspace, t]);

  const {
    runShell, completeWorktreeCleanup, updateSessionUI, updateSessionsUI, reconcileWorkspaceState,
  } = useSessionMaintenanceActions({
    workspace: state.workspace, workspaceGeneration: state.workspaceGeneration, selectedSessionId: selected,
    busy, command, setWorkspaceState: setState, closeSessionTabs, setBusy, setError,
    setWorktreeCleanupTarget, refreshCurrent: conversation.refresh, resetSessionRuntime: conversation.resetData,
  });

  const targets = useComposerTargets({ workspace: state.workspace, labels: t, addPanelQuote: panel.addQuote, onNotice: setNotice });

  const projects = useProjects({
    directory, switching: opening,
    state, activeRunIds, recent: recentProjects, missing: missingProjects, arrival, setRoute, openWorkspace, pickWorkspace, updateSessionUI, setError,
    front: workbenchState.mode === "ide" ? (chat.open ? chat.active : "") : selected,
    onLeave: () => {
      conversation.resetComposer();
      panel.resetComposer();
      clearEvents();
      setSidebarDrawerOpen(false);
      setWorktreeCleanupTarget(null);
      // An Undo belongs to the project whose sessions it changed.
      setNotice(null);
    },
  });

  useIsland({ locale, policy, maxSteps, onOpen: (path, sessionId) => {
    setPaletteOpen(false);
    setSidebarDrawerOpen(false);
    if (window.innerWidth < INSPECTOR_DOCK_MIN) setAuxiliary((prev) => ({ ...prev, open: false }));
    void projects.go(path, { kind: "thread", sessionId, view: "conversation" });
  } });

  function newTask() {
    conversation.resetComposer();
    setRoute({ kind: "new-task" });
    setSidebarDrawerOpen(false);
    targets.focusComposerSoon();
  }

  async function goTo(path: string, next: WorkspaceRoute) {
    if (next.kind === "new-task" && path === state.workspace && !opening) return newTask();
    if (await projects.go(path, next) && next.kind === "new-task") targets.focusComposerSoon();
  }

  async function newTaskInFolder() {
    if (await projects.pick({ kind: "new-task" })) targets.focusComposerSoon();
  }

  // The confirmation reads the thread's worktree through its project, which is opened for it.
  async function deleteThread({ path, session: { id: sessionId } }: ListedThread) {
    if (path !== state.workspace && !await projects.go(path, { kind: "thread", sessionId })) return;
    setWorktreeCleanupTarget({ mode: "delete", sessionId, workspace: path, workspaceGen: currentWorkspaceGeneration(setState) });
  }

  function newPanelConversation() {
    panel.resetComposer();
    workbench.dispatch({ type: "chatOpen", sessionId: "" });
    targets.focusPanelComposer();
  }
  return (
    <WorkspaceView
      route={route}
      workbenchState={workbenchState}
      conversation={conversation}
      panel={panel}
      parent={parent}
      locale={locale}
      labels={t}
      themePreference={themePreference}
      workspace={state.workspace} workspaceGeneration={state.workspaceGeneration ?? 0}
      sessions={state.sessions}
      liveRevision={liveRevision}
      activeRunIds={activeRunIds}
      groups={sessionGroups}
      recentProjects={recentProjects}
      missingProjects={missingProjects} onRemoveRecentProject={removeRecentProject}
      selectedSessionId={selected}
      health={health}
      pressure={pressure}
      layout={layout}
      sidebarDrawerOpen={sidebarDrawerOpen}
      projects={projects}
      auxiliary={auxiliary}
      inspectorTab={inspectorTab}
      settings={settings}
      paletteOpen={paletteOpen}
      events={selectedEvents}
      inspectorSubject={subject}
      inspectorEvents={subjectEvents}
      panelEvents={panelEvents}
      config={config}
      configError={configError}
      catalog={catalog}
      trusting={trusting}
      configuredModels={configuredModels}
      policy={policy}
      maxSteps={maxSteps}
      command={command}
      lspCommand={lspCommand}
      lspArgs={lspArgs}
      lspLanguage={lspLanguage}
      lspStatus={lspStatus}
      lspDiagnosticPath={lspDiagnosticPath}
      lspDiagnostics={lspDiagnostics}
      lspDiagnosticsState={lspDiagnosticsState}
      busy={busy || opening || directory === null}
      worktreeCleanupTarget={worktreeCleanupTarget}
      error={error}
      notice={notice}
      ompImport={ompImport}
      textareaRef={targets.composerRef}
      panelTextareaRef={targets.panelComposerRef}
      onSetRoute={setRoute}
      onLayoutChange={setLayout}
      onSidebarDrawerOpenChange={setSidebarDrawerOpen}
      onSettingsChange={setSettings}
      onPaletteOpenChange={setPaletteOpen}
      onAuxiliaryChange={setAuxiliary}
      onInspectorTabChange={setInspectorTab}
      onWorktreeCleanupTargetChange={setWorktreeCleanupTarget}
      onWorktreeCleanupCompleted={(deletedSessionIds, completedWorkspace) => void completeWorktreeCleanup(deletedSessionIds, completedWorkspace)}
      onNewTask={newTask}
      onNewTaskInFolder={() => void newTaskInFolder()}
      onNewPanelConversation={newPanelConversation}
      onAskAgent={targets.askAgent}
      onFocusComposer={targets.focusComposer}
      onPickModel={targets.pickModel}
      onPickWorkspace={() => void projects.pick()}
      onOpenWorkspace={(path) => void projects.open(path)}
      onGo={(path, next) => void goTo(path, next)}
      onDeleteThread={(thread) => void deleteThread(thread)}
      onCreateDebugConversation={() => createDebugConversation(t.rdDebugGoal, setState)}
      onRenameSession={(sessionId, title) => void updateSessionUI(sessionId, { title })}
      onPinSession={(sessionId, pinned) => void updateSessionUI(sessionId, { pinned })}
      onArchiveSession={(sessionId, archived) => void updateSessionUI(sessionId, { archived })}
      onUpdateSessions={updateSessionsUI}
      onLocaleChange={setLocale}
      onThemePreferenceChange={setThemePreference}
      onDaemonRestarted={refreshAfterRestart}
      onConfigChanged={() => { void refreshConfig(); void catalog.reload().catch(() => undefined); }}
      {...projectTrust}
      onError={setError}
      onClearError={() => setError("")}
      onNotice={setNotice}
      onPolicyChange={setPolicy}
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
        setAuxiliary({ view: "inspector", open: true });
        setInspectorTab("run");
      }}
      onRunShell={runShell}
      onDelegationChange={(sessionId, delegation) => void updateSessionUI(sessionId, { delegation })}
      onReconcileWorkspaceState={reconcileWorkspaceState}
    />
  );
}
