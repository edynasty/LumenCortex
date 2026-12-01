import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { InspectorTab } from "./components/inspector/inspector-types";
import { WorkspaceView } from "./app/WorkspaceView";
import type { AppNotice } from "./app/NoticeToast";
import type { SettingsState } from "./app/useWorkspaceCommands";
import { useAgentCatalog } from "./app/hooks/useAgentCatalog";
import { useConversation } from "./app/hooks/useConversation";
import { useLSPController } from "./app/hooks/useLSPController";
import { useRuntimeEvents } from "./app/hooks/useRuntimeEvents";
import { useInspectorSubject } from "./app/hooks/useInspectorSubject";
import { useSessionMaintenanceActions } from "./app/hooks/useSessionMaintenanceActions";
import { useProjectSwitch } from "./app/hooks/useProjectSwitch";
import { useComposerDrafts } from "./app/hooks/useComposerDraft";
import { closeSessionTabs, useWorkbenchRoute } from "./app/hooks/useWorkbenchRoute";
import { useOmpImportSheet, useWorkspaceController } from "./app/hooks/useWorkspaceController";
import { modelOptions } from "./app/model-selection";
import { useComposerPreferences } from "./app/hooks/useComposerPreferences";
import { createDebugConversation } from "./app/hooks/debug-conversation";
import { buildSidebarGroups } from "./app/presentation-model";
import { bridge } from "./lib/bridge";
import { copy, initialLocale, type Locale } from "./lib/i18n/app-copy";
import { sessionUI } from "./lib/session-ui";
import { useThemePreference } from "./lib/theme";
import { useLayoutPreference } from "./lib/layout-preference";
import type { RuntimeEvent } from "./types";
import type { WorktreeCleanupTarget } from "./components/worktree/WorktreeCleanupDialog";
import { workbench } from "./workbench/store/store";
import type { IdeState } from "./workbench/store/types";
import { QUOTE_MAX, quoteSelection } from "./app/hooks/useEditorSelectionQuotes";
import { checkoutName } from "./components/ide/checkout-endpoint";
import { selectionIn } from "./components/ide/code/CodeView";

// The Agent panel's new conversation keeps its own unsent text; the Agents one is under "".
const PANEL_NEW_DRAFT = "panel:new";

/** A conversation's events: its own and the window's, none of another thread's. */
function eventsOf(events: RuntimeEvent[], sessionId: string) {
  return events.filter((event) => !sessionId || !event.sessionId || event.sessionId === sessionId);
}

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
      conversation.resetComposer();
      panel.resetComposer();
      clearEvents();
      setInspectorOpen(false);
      setSidebarDrawerOpen(false);
      // An Undo belongs to the project whose sessions it changed.
      setNotice(null);
    },
  });
  const { route, setRoute, selectedSessionId: selected, workbenchState } = useWorkbenchRoute({ workspace: state.workspace, sessions: state.sessions });
  const chat = workbenchState.ide.chat;

  const [sidebarDrawerOpen, setSidebarDrawerOpen] = useState(false);
  const [settings, setSettings] = useState<SettingsState>({ open: false, pane: "general", mounted: false });
  const [paletteOpen, setPaletteOpen] = useState(false); // command palette
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [inspectorTab, setInspectorTab] = useState<InspectorTab>("task");
  const [worktreeCleanupTarget, setWorktreeCleanupTarget] = useState<WorktreeCleanupTarget | null>(null);
  const composerRef = useRef<HTMLTextAreaElement | null>(null);
  const panelComposerRef = useRef<HTMLTextAreaElement | null>(null);

  // What every composer shares: the window's drafts, agent catalog, permission and remembered model
  // (docs/desktop-2.0/module-3-ide/DESIGN.md §3.4). Each conversation keeps its own agent, model and
  // attachments, so each composer sends what it shows.
  const drafts = useComposerDrafts();
  const catalog = useAgentCatalog({ workspace: state.workspace });
  const { policy, setPolicy, rememberModel, usableModel } = useComposerPreferences(config.models);
  const activeRunIds = useMemo(() => new Set(state.activeRuns.map((run) => run.sessionId)), [state.activeRuns]);
  const shared = {
    workspace: state.workspace,
    sessions: state.sessions,
    activeRunIds,
    config,
    catalog,
    drafts,
    policy,
    preferredModel: usableModel,
    rememberModel,
    maxSteps,
    labels: t,
    setWorkspaceState: setState,
    setError,
  };
  // The Agents workspace's conversation: the thread its active tab shows, or a new one.
  const conversation = useConversation({
    ...shared,
    sessionId: selected,
    newDraftKey: "",
    busy,
    setBusy,
    onCreated: (sessionId) => setRoute({ kind: "thread", sessionId }),
    onReviewSent: (sessionId) => {
      setRoute({ kind: "thread", sessionId });
      setInspectorOpen(false);
    },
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
  const health = state.health;
  const pressure = health && health.budget.softBytes > 0 ? Math.min(100, (health.usedBytes / health.budget.softBytes) * 100) : 0;
  const selectedEvents = useMemo(() => eventsOf(events, selected), [events, selected]);
  const panelEvents = useMemo(() => eventsOf(events, chat.active), [events, chat.active]);
  const subjectEvents = useMemo(() => eventsOf(events, subject.sessionId), [events, subject.sessionId]);
  const configuredModels = useMemo(() => modelOptions(config), [config]);
  const sessionGroups = useMemo(() => buildSidebarGroups({
    sessions: state.sessions,
    activeRunIds,
    workspace: state.workspace,
    // The app copy carries every status and group label the sidebar needs.
    labels: t,
  }), [activeRunIds, state.sessions, state.workspace, t]);

  const {
    runShell,
    completeWorktreeCleanup,
    updateSessionUI,
    updateSessionsUI,
  } = useSessionMaintenanceActions({
    workspace: state.workspace,
    selectedSessionId: selected,
    busy,
    command,
    setWorkspaceState: setState,
    closeSessionTabs,
    setBusy,
    setError,
    setWorktreeCleanupTarget,
    refreshCurrent: conversation.refresh,
    resetSessionRuntime: conversation.resetData,
  });

  function newTask() {
    conversation.resetComposer();
    setRoute({ kind: "new-task" });
    setInspectorOpen(false);
    setSidebarDrawerOpen(false);
    window.setTimeout(() => composerRef.current?.focus(), 0);
  }

  // The panel's composer takes the keyboard once the panel is on screen; the command that asked showed it
  // (docked, or a drawer in a narrow window).
  const focusPanelComposer = () => window.setTimeout(() => panelComposerRef.current?.focus(), 0);
  function newPanelConversation() {
    panel.resetComposer();
    workbench.dispatch({ type: "chatOpen", sessionId: "" });
    focusPanelComposer();
  }
  /**
   * ⌘L with code selected in the IDE quotes it into the Agent panel's composer (DT-D12): the selection
   * of the editor group holding focus, else of the active group. Without a selection ⌘L only focuses.
   */
  function quoteEditorSelection(ide: IdeState) {
    const groupId = document.activeElement?.closest<HTMLElement>("[data-ide-group]")?.dataset.ideGroup ?? ide.activeGroupId;
    const group = document.querySelector<HTMLElement>(`[data-ide-group="${groupId}"]`);
    const selection = group ? selectionIn(group) : null;
    const quote = selection ? quoteSelection(selection, checkoutName(ide.checkout, t)) : null;
    if (!quote) return;
    const added = panel.addQuote(quote);
    if (added === "full") setNotice({ text: t.quoteLimit(QUOTE_MAX) });
  }

  function askAgent(): boolean {
    const shell = workbench.getState();
    if (shell.mode === "ide") {
      quoteEditorSelection(shell.ide);
      focusPanelComposer();
      return true;
    }
    if (!composerRef.current) return false;
    composerRef.current.focus();
    return true;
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
      workspace={state.workspace}
      sessions={state.sessions}
      activeRunIds={activeRunIds}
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
      inspectorSubject={subject}
      inspectorEvents={subjectEvents}
      panelEvents={panelEvents}
      config={config}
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
      busy={busy || opening}
      worktreeCleanupTarget={worktreeCleanupTarget}
      error={error}
      notice={notice}
      ompImport={ompImport}
      textareaRef={composerRef}
      panelTextareaRef={panelComposerRef}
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
      onNewPanelConversation={newPanelConversation}
      onAskAgent={askAgent}
      onPickWorkspace={projectSwitch.pickWorkspace}
      onOpenWorkspace={projectSwitch.openWorkspace}
      onCreateDebugConversation={() => createDebugConversation(t.rdDebugGoal, setState)}
      projectSwitch={projectSwitch.confirm}
      onRenameSession={(sessionId, title) => void updateSessionUI(sessionId, { title })}
      onPinSession={(sessionId, pinned) => void updateSessionUI(sessionId, { pinned })}
      onArchiveSession={(sessionId, archived) => void updateSessionUI(sessionId, { archived })}
      onUpdateSessions={updateSessionsUI}
      onLocaleChange={setLocale}
      onThemePreferenceChange={setThemePreference}
      onConfigChanged={() => { void refreshConfig(); void catalog.reload().catch(() => undefined); }}
      onTrustWorkspace={() => void trustWorkspace().then(() => catalog.reload()).catch(() => undefined)}
      onMigrateSubagentModel={() => void migrateSubagentModel().then(() => catalog.reload()).catch(() => undefined)}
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
        setInspectorOpen(true);
        setInspectorTab("run");
      }}
      onRunShell={runShell}
      onDelegationChange={(sessionId, delegation) => void updateSessionUI(sessionId, { delegation })}
    />
  );
}
