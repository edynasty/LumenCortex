import { useMemo, useRef } from "react";
import { HarnessRegistryContext, isExternal } from "./hooks/useHarness";
import { HarnessTerminalContext, useHarnessTerminal } from "../components/terminal/harness-login";
import { MAX_TERMINALS } from "../components/terminal/useTerminalInstances";
import { fill } from "../lib/i18n/fill";
import { placeOf } from "../lib/projects";
import { ProjectPicker } from "../components/composer/ProjectPicker";
import { sidebarCopy } from "../components/sidebar/sidebar-copy";
import type { CommandId } from "../workbench/commands/default-keybindings";
import { usePluginCatalog } from "../components/plugins/usePluginCatalog";
import { useIdeController } from "./hooks/useIdeController";
import { useIdeNavigate } from "./hooks/useIdeNavigate";
import { useIsland } from "./hooks/useIsland";
import { IdeSwitchDialog } from "./IdeSwitchDialog";
import type { EditorSelectionQuote } from "./hooks/useEditorSelectionQuotes";
import { useWorkspaceDebug } from "./hooks/useWorkspaceDebug";
import { usePanelDock } from "./hooks/usePanelDock";
import { agentName } from "./agent-catalog";
import { AgentPanel } from "./AgentPanel";
import { WorkspaceChrome } from "./WorkspaceChrome";
import { AgentsInspector } from "./AgentsInspector";
import { ThreadChanges } from "./ThreadChanges";
import { WorkspaceLayers } from "./WorkspaceLayers";
import { WorkspaceRouteContent } from "./WorkspaceRouteContent";
import { useWorkspacePages } from "./useWorkspacePages";
import { useWorkspaceCommands } from "./useWorkspaceCommands";
import { workbench } from "../workbench/store/store";
import type { ShellActions } from "../components/app-shell/AppShell";
import type { InspectorTab } from "../components/inspector/inspector-types";
import { WorkspaceWelcome } from "./WorkspaceWelcome";
import { MuseView } from "../components/muse/MuseView";
import { PulseInbox } from "../components/sessions/PulseInbox";
import { useNeedsYou } from "./hooks/useNeedsYou";
import { HomeSections, useHomeSections } from "../components/home/HomeSections";
import type { WorkspaceViewProps as Props } from "./workspace-view-props";

export function WorkspaceView(props: Props) {
  const { route, conversation: c, labels, workspace, groups, settings, error, projects } = props;
  const current = c.session;
  const place = placeOf(workspace, projects.loosePath, sidebarCopy[props.locale].loose);
  const inspectorShowsCurrent = ["", current?.id].includes(props.workbenchState.agents.inspectorPin);
  const openInspector = (tab: InspectorTab) => () => {
    props.onInspectorTabChange(tab);
    props.onAuxiliaryChange({ view: "inspector", open: true });
  };
  const openChecks = inspectorShowsCurrent ? openInspector("checks") : undefined;
  // The context whisper's click: the Context page (tab "window"), where its item is brought into view.
  const openContext = inspectorShowsCurrent ? openInspector("window") : undefined;
  const closeAuxiliary = () => props.onAuxiliaryChange({ ...props.auxiliary, open: false });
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
  const login = useHarnessTerminal(workspace, props.workspaceGeneration ?? 0, c.harness.canInteract, props.config.globalDigest, () => {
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
  const page = useWorkspacePages(props, {
    harnesses: c.harness.registry,
    onOpenFileInIde: (session, path, line) => void ideNav.navigate({ session, checkoutKey: "", path, line }),
  });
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
  useIsland(props, { openSettings, closeSettings, closeQuickOpen: ide.quickOpen.onClose, closeAuxiliary, inAgents });

  const overlays = (
    <WorkspaceLayers
      route={route}
      workbenchState={props.workbenchState}
      quickOpen={ide.quickOpen}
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
      onTrustInline={props.onTrustInline}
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
    if (route.kind === "muse") return (
      <div className="lc-window is-welcome">
        <header className="toolbar drag-region"><div className="toolbar-lead" /></header>
        <MuseView title={labels.botPage} onBack={() => props.onSetRoute({ kind: "new-task" })} />
        {overlays}
      </div>
    );
    return (
      <WorkspaceWelcome
        onMuse={() => navigate("muse")}
        labels={labels}
        recentProjects={props.recentProjects.filter((path) => path !== projects.loosePath)}
        missingProjects={props.missingProjects}
        onRemoveRecentProject={props.onRemoveRecentProject}
        busy={props.busy}
        onPickWorkspace={props.onPickWorkspace}
        onOpenWorkspace={props.onOpenWorkspace}
        onNoProject={projects.loosePath ? () => props.onGo(projects.loosePath, { kind: "new-task" }) : undefined}
        overlays={overlays}
      />
    );
  }

  return (
    <HarnessRegistryContext.Provider value={c.harness.registry}>
    <HarnessTerminalContext.Provider value={login}>
    <WorkspaceChrome
      shell={shell}
      ide={ide}
      ideDebug={debug}
      panel={panel}
      terminalTrust={{ trusted: props.config.trusted, trusting: props.trusting, onTrust: props.onTrustInline }}
      debugLinks={{ onOpenConversation: openThread, onOpenSettings: () => openSettings("debug"), onReopenProject: () => props.onOpenWorkspace(workspace), onCreateConversation: props.onCreateDebugConversation, onOpenTimeline: openTimeline }}
      debugAgents={{ activeRunIds: nativeRuns, sessions: props.sessions }}
      route={route}
      current={current}
      parent={props.parent}
      runtime={c.runtime}
      locale={props.locale}
      labels={labels}
      workspace={workspace}
      place={place}
      workspaceGeneration={props.workspaceGeneration}
      groups={groups}
      projects={projects}
      onRemoveRecentProject={props.onRemoveRecentProject}
      selectedSessionId={props.selectedSessionId}
      plugins={plugins.catalog?.plugins ?? []}
      pluginsLoading={plugins.state === "loading"}
      layout={props.layout}
      sidebarDrawerOpen={props.sidebarDrawerOpen}
      auxiliary={props.auxiliary}
      inspector={(
        <AgentsInspector
          {...props}
          modelRef={c.modelRef}
          frontRunning={c.running}
          external={c.harness.external}
          onModelChange={c.selectModel}
          agentCeiling={selectedAgent ? { policy: selectedAgent.policy, label: agentName(selectedAgent, labels) } : undefined}
          configKey={props.config.globalDigest}
          trusted={props.config.workspace === workspace && workspace ? props.config.trusted : undefined}
          onOpenFile={(path) => void ideNav.navigate({ checkoutKey: "", path })}
          onOpenProviders={openProviders}
          onClose={closeAuxiliary}
        />
      )}
      changes={current && (
        <ThreadChanges
          session={current}
          conversation={c}
          reveal={props.auxiliary.reveal}
          labels={labels}
          onOpenInIde={(path, line) => void ideNav.navigate({ session: current.id, path, line })}
          onMaximize={() => props.onSetRoute({ kind: "thread", sessionId: current.id, view: "changes" })}
          onClose={closeAuxiliary}
        />
      )}
      agentPanel={(
        <AgentPanel
          chat={props.workbenchState.ide.chat}
          conversation={props.panel}
          groups={groups}
          sessions={props.sessions}
          activeRunIds={props.activeRunIds}
          place={place}
          locale={props.locale}
          labels={labels}
          config={props.config}
          trusting={props.trusting}
          policy={props.policy}
          events={props.panelEvents}
          textareaRef={props.panelTextareaRef}
          onTrustWorkspace={props.onTrustWorkspace}
          onPolicyChange={props.onPolicyChange}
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
      onAuxiliaryChange={props.onAuxiliaryChange}
      onOpenSettings={() => openSettings()}
      onOpenPalette={() => props.onPaletteOpenChange(true)}
      onNewTask={props.onNewTask}
      onOpenImport={async (sourceId, path = workspace) => {
        if (path !== workspace || projects.opening) {
          if (!await projects.go(path, { kind: "new-task" })) return;
        }
        props.ompImport.openFor(sourceId, path);
      }}
      onPickWorkspace={props.onPickWorkspace}
      onGo={props.onGo}
      onDeleteThread={props.onDeleteThread}
      onCleanupWorktree={() => current && props.onWorktreeCleanupTargetChange({ mode: "remove", sessionId: current.id, workspace, workspaceGen: props.workspaceGeneration, checkoutIdentity: c.runtime.owner === current.id ? c.runtime.checkoutIdentity : undefined })}
      onCancelAgent={() => void c.cancel()}
      onStartAgent={() => void c.start()}
    >
      <WorkspaceRouteContent
        pageContent={route.kind === "muse" ? <MuseView workspace={workspace} workspaceGeneration={props.workspaceGeneration} title={labels.botPage} initialObjective={route.initialObjective} onObjectiveConsumed={route.onObjectiveConsumed} /> : page.content}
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
        homeProject={(
          <ProjectPicker
            place={place}
            projects={projects.projects}
            loosePath={projects.loosePath}
            locale={props.locale}
            disabled={props.busy}
            onChoose={(path) => props.onGo(path, { kind: "new-task" })}
            onOpenFolder={props.onNewTaskInFolder}
          />
        )}
        route={route}
        conversation={c}
        labels={labels}
        workspace={workspace}
        place={place}
        workspaceGeneration={props.workspaceGeneration}
        config={props.config}
        trusting={props.trusting}
        policy={props.policy}
        textareaRef={props.textareaRef}
        events={props.events}
        onTrustWorkspace={props.onTrustWorkspace}
        onPolicyChange={props.onPolicyChange}
        onOpenSettings={openSettings}
        onOpenSession={(sessionId) => props.onSetRoute({ kind: "thread", sessionId })}
        onDelegationChange={props.onDelegationChange}
        onOpenChecks={openChecks}
        onOpenContext={openContext}
        onOpenChanges={(sessionId, path) => props.onAuxiliaryChange({ view: "changes", open: true, reveal: path ? { sessionId, path, nonce: Date.now() } : undefined })}
        onOpenInIde={(sessionId) => void ideNav.navigate({ session: sessionId })}
        onOpenFileInIde={(sessionId, path, line) => void ideNav.navigate({ session: sessionId, path, line })}
        onJumpToQuote={jumpToQuote}
      />
      <IdeSwitchDialog ask={ideNav.ask} labels={labels} onCancel={ideNav.cancelAsk} />
    </WorkspaceChrome>
    </HarnessTerminalContext.Provider>
    </HarnessRegistryContext.Provider>
  );
}
