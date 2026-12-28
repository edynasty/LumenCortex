import { useMemo, useRef } from "react";
import { isExternal } from "./hooks/useHarness";
import { HarnessTerminalContext, useHarnessTerminal } from "../components/terminal/harness-login";
import { MAX_TERMINALS } from "../components/terminal/useTerminalInstances";
import { fill } from "../lib/i18n/fill";
import type { CommandId } from "../workbench/commands/default-keybindings";
import { usePluginCatalog } from "../components/plugins/usePluginCatalog";
import { useIdeController } from "./hooks/useIdeController";
import { useIdeNavigate } from "./hooks/useIdeNavigate";
import { IdeSwitchDialog } from "./IdeSwitchDialog";
import type { EditorSelectionQuote } from "./hooks/useEditorSelectionQuotes";
import { useWorkspaceDebug } from "./hooks/useWorkspaceDebug";
import { usePanelDock } from "./hooks/usePanelDock";
import { agentName } from "./agent-catalog";
import { AgentPanel } from "./AgentPanel";
import { WorkspaceChrome } from "./WorkspaceChrome";
import { AgentsInspector } from "./AgentsInspector";
import { WorkspaceLayers } from "./WorkspaceLayers";
import { WorkspaceRouteContent } from "./WorkspaceRouteContent";
import { useWorkspacePages } from "./useWorkspacePages";
import { useWorkspaceCommands } from "./useWorkspaceCommands";
import { workbench } from "../workbench/store/store";
import type { ShellActions } from "../components/app-shell/AppShell";
import { WorkspaceWelcome } from "./WorkspaceWelcome";
import { PulseInbox } from "../components/sessions/PulseInbox";
import { useNeedsYou } from "./hooks/useNeedsYou";
import { HomeSections, useHomeSections } from "../components/home/HomeSections";
import type { WorkspaceViewProps as Props } from "./workspace-view-props";

export function WorkspaceView(props: Props) {
  const { route, conversation: c, labels, workspace, groups, settings, error } = props;
  const current = c.session;
  const inspectorShowsCurrent = ["", current?.id].includes(props.workbenchState.agents.inspectorPin);
  const openChecks = inspectorShowsCurrent ? () => { props.onInspectorTabChange("checks"); props.onInspectorOpenChange(true); } : undefined;
  // The context whisper's click: the Context page (tab "window"), where its item is brought into view.
  const openContext = inspectorShowsCurrent ? () => { props.onInspectorTabChange("window"); props.onInspectorOpenChange(true); } : undefined;
  // The Run pane is capped by the same agent the composer names (ADR-0009), so both agree.
  const selectedAgent = c.selectedAgent;

  // The window shell's actions, set while AppShell is mounted; the keymap and the rail drive the shell through it.
  const shell = useRef<ShellActions | null>(null);
  const runCommand = useRef<(command: CommandId) => boolean>(() => false);
  const ide = useIdeController({
    checkoutUnavailable: labels.ideNavNoCheckout,
    workspace, workbenchState: props.workbenchState, onError: props.onError,
    // The editor head's Ask Agent is the ⌘L command, which also shows the Agent panel first.
    onAskAgent: () => runCommand.current("agent.ask"),
  });
  // Agents -> IDE (CP-F09): the delivery tail's Review in IDE, quote chips and context sources.
  const ideNav = useIdeNavigate({ workspace, checkout: ide.checkout, tetherError: ide.tether.error, labels, onError: props.onError, onNotice: props.onNotice });
  const jumpToQuote = (quote: EditorSelectionQuote) =>
    void ideNav.navigate({ checkoutKey: quote.checkoutKey, path: quote.path, line: quote.startLine, revision: quote.revision });
  const debug = useWorkspaceDebug({ workspace, workbenchState: props.workbenchState, ide, sessions: props.sessions, labels, onError: props.onError });
  const panel = usePanelDock(props.workbenchState.mode);
  const login = useHarnessTerminal(workspace, props.workspaceGeneration ?? 0, () => {
    if (!panel.open || panel.shown !== "terminal") panel.toggleTerminal();
  }, () => props.onError(fill(labels.terminalAddLimit, { max: MAX_TERMINALS })));
  const nativeRuns = useMemo(() => {
    const ids = new Set(props.activeRunIds);
    for (const row of props.sessions) if (isExternal(row)) ids.delete(row.id);
    return ids;
  }, [props.sessions, props.activeRunIds]);
  const { run, navigate, openSessionsFolder, openSettings, closeSettings, openThread, openTimeline, paletteActions, recovery } = useWorkspaceCommands({ ...props, current, shell, ide, debug, panel });
  runCommand.current = run;
  const plugins = usePluginCatalog({ workspace, workspaceGeneration: props.workspaceGeneration, labels, onError: props.onError });
  const page = useWorkspacePages(props);
  const home = useHomeSections(props.sessions, props.activeRunIds);
  const needsYou = useNeedsYou(
    props.sessions,
    props.activeRunIds,
    props.policy,
    props.maxSteps,
    props.onReconcileWorkspaceState,
    workspace,
    props.workspaceGeneration,
  );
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
      workspaceGeneration={props.workspaceGeneration}
      config={props.config}
      configError={props.configError}
      trusting={props.trusting}
      health={props.health}
      plugins={plugins}
      agents={props.catalog}
      sessionId={c.harness.external ? "" : current?.id || ""}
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
      onDaemonRestarted={props.onDaemonRestarted}
      onError={props.onError}
      onPaletteOpenChange={props.onPaletteOpenChange}
      onSetRoute={props.onSetRoute}
      onOpenThread={openThread}
      onWorktreeCleanupTargetChange={props.onWorktreeCleanupTargetChange}
      onWorktreeCleanupCompleted={(deletedSessionIds) => {
        page.onSessionsDeleted(deletedSessionIds);
        props.onWorktreeCleanupCompleted(deletedSessionIds);
      }}
      onCrossWorkspaceDeleted={(deletedSessionIds, targetWorkspace) => {
        page.onSessionsDeleted(deletedSessionIds, targetWorkspace);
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
    <HarnessTerminalContext.Provider value={login}>
    <WorkspaceChrome
      shell={shell}
      ide={ide}
      ideDebug={debug}
      panel={panel}
      terminalTrust={{ trusted: props.config.trusted, trusting: props.trusting, onTrust: props.onTrustFromTerminal }}
      debugLinks={{ onOpenConversation: openThread, onOpenSettings: () => openSettings("debug"), onReopenProject: () => props.onOpenWorkspace(workspace), onCreateConversation: props.onCreateDebugConversation, onOpenTimeline: openTimeline }}
      debugAgents={{ activeRunIds: nativeRuns, sessions: props.sessions }}
      pageSidebar={page.sidebar}
      route={route}
      current={current}
      parent={props.parent}
      runtime={c.runtime}
      locale={props.locale}
      labels={labels}
      workspace={workspace}
      workspaceGeneration={props.workspaceGeneration}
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
          external={c.harness.external}
          onModelChange={c.selectModel}
          agentCeiling={selectedAgent ? { policy: selectedAgent.policy, label: agentName(selectedAgent, labels) } : undefined}
          configKey={props.config.globalDigest}
          onOpenFile={(path) => void ideNav.navigate({ checkoutKey: "", path })}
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
          onJumpToQuote={jumpToQuote}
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
      onDeleteSession={(sessionId) => props.onWorktreeCleanupTargetChange({ mode: "delete", sessionId, workspace, workspaceGen: props.workspaceGeneration })}
      onCleanupWorktree={() => current && props.onWorktreeCleanupTargetChange({ mode: "remove", sessionId: current.id, workspace, workspaceGen: props.workspaceGeneration, checkoutIdentity: c.runtime.owner === current.id ? c.runtime.checkoutIdentity : undefined })}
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
        workspaceGeneration={props.workspaceGeneration}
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
        onOpenContext={openContext}
        onOpenChanges={(sessionId) => props.onSetRoute({ kind: "thread", sessionId, view: "changes" })}
        onOpenInIde={(sessionId) => void ideNav.navigate({ session: sessionId })}
        onOpenFileInIde={(sessionId, path) => void ideNav.navigate({ session: sessionId, path })}
        onJumpToQuote={jumpToQuote}
      />
      <IdeSwitchDialog ask={ideNav.ask} labels={labels} onCancel={ideNav.cancelAsk} />
    </WorkspaceChrome>
    </HarnessTerminalContext.Provider>
  );
}
