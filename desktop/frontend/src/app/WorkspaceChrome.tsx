/*
 * The project window: the Agents and IDE workspaces in one shell (docs/desktop-2.0/module-1-shell/
 * DESIGN.md §6). The furniture stays put (the sidebar frame, the main sheet, the right-hand column, the
 * bottom panel); a mode switch swaps what is in it. Both workspaces' sidebars and main content are
 * stacked (ModeStack), so the one behind keeps its scroll, typed text and running work. The title row and
 * the layout (sidebar, right column, panel) belong to the workspace in front: Agents has the projects'
 * sidebar and, on the right, the inspector or a thread's changes; the IDE has its activity bar and side bar
 * and, on the right, the Agent panel (module-3-ide/DESIGN.md §3). The terminal is one per window and each workspace remembers whether its
 * panel is open; the IDE's panel also holds the Debug Console (WorkspacePanel).
 */
import { useMemo, useState, type MutableRefObject, type ReactNode } from "react";
import { checkoutName } from "../components/ide/checkout-endpoint";
import type { ShellActions } from "../components/app-shell/AppShell";
import { AppShell } from "../components/app-shell/AppShell";
import { TitleNav, WorkspaceTopbar } from "../components/app-shell/WorkspaceTopbar";
import { PageBar } from "../components/app-shell/PageBar";
import { ActivityBar } from "../components/ide/ActivityBar";
import { EditorArea, focusEditorGroup } from "../components/ide/EditorArea";
import { IdeSideBar } from "../components/ide/IdeSideBar";
import type { DebugAgentRuns } from "../components/ide/debug/DebugAgents";
import type { DebugLinks } from "../components/ide/debug/DebugView";
import type { IdeDebug } from "../components/ide/debug/useIdeDebug";
import type { TerminalTrust } from "../components/terminal/types";
import { IdeStatusBar } from "../components/ide/IdeStatusBar";
import { IdeTopbar } from "../components/ide/IdeTopbar";
import { Sidebar } from "../components/sidebar/Sidebar";
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import { defaultLayoutPreference, paneBounds, type LayoutPreference } from "../lib/layout-preference";
import type { ListedThread, Place } from "../lib/projects";
import type { ThreadGroup } from "../lib/thread-groups";
import type { Projects } from "./hooks/useProjects";
import { useInspectorSpecs, type Auxiliary } from "./inspector-specs";
import type { PluginInfo, Session, SessionRuntimeView } from "../types";
import type { IdeController } from "./hooks/useIdeController";
import { checkoutSegmentProps } from "./hooks/useTether";
import { useRunAnnouncement } from "./hooks/useRunAnnouncement";
import type { PanelDock } from "./hooks/usePanelDock";
import { WorkspacePanel } from "./WorkspacePanel";
import { carriesInspector, routePage, type WorkspacePage, type WorkspaceRoute } from "./workspace-route";
import { useExecutionEnabled } from "../lib/execution-capability";
import { WorkspaceTabs } from "./WorkspaceTabs";
import { ModeStack } from "../workbench/mode/ModeStack";
import { TitleModeSwitch, type InboxRequest } from "./TitleModeSwitch";
import { useModeFocus } from "../workbench/mode/useModeFocus";
import { activeTab, canGoBack, canGoForward, currentPosition } from "../workbench/store/reducer";
import { workbench } from "../workbench/store/store";
import type { WorkbenchState } from "../workbench/store/types";
import { bounded } from "../components/primitives/ContributionBoundary";

export type WorkspaceChromeProps = {
  children: ReactNode;
  /** Window-level layers (settings sheet, palette, dialogs) rendered inside the window container. */
  overlays: ReactNode;
  route: WorkspaceRoute;
  current?: Session;
  parent?: Session;
  runtime: SessionRuntimeView;
  locale: Locale;
  labels: AppCopy;
  workspace: string;
  /** The open project as the IDE names it. */
  place: Place;
  workspaceGeneration?: number;
  groups: ThreadGroup[];
  projects: Projects;
  onRemoveRecentProject: (path: string) => void;
  selectedSessionId: string;
  shell: MutableRefObject<ShellActions | null>;
  /** The IDE workspace's state and actions. */
  ide: IdeController;
  /** The IDE's program debugging: Run and Debug, the gutters, the debug toolbar and the Debug Console show it. */
  ideDebug: IdeDebug;
  /** The bottom panel: the terminal, and in the IDE the Debug Console (held by WorkspaceView for the keys). */
  panel: PanelDock;
  terminalTrust: TerminalTrust;
  /** What Run and Debug reaches outside the IDE: the Agent panel, Settings, the project, Core. */
  debugLinks: DebugLinks;
  /** The project's runs in progress, for Run and Debug's Agents part (module-4-debug DESIGN §3.13). */
  debugAgents: DebugAgentRuns;
  /** Core's plugins, for the sidebar's pinned entries. */
  plugins: PluginInfo[];
  pluginsLoading: boolean;
  layout: LayoutPreference;
  sidebarDrawerOpen: boolean;
  auxiliary: Auxiliary;
  /** The Agents workspace's inspector (AgentsInspector); shown on the thread and new-task pages. */
  inspector: ReactNode;
  /** What the thread in front changed, beside its conversation. */
  changes: ReactNode;
  /** The IDE workspace's Agent panel (AgentPanel): its right-hand column. */
  agentPanel: ReactNode;
  settingsOpen: boolean;
  running: boolean;
  busy: boolean;
  onSetRoute: (route: WorkspaceRoute) => void;
  onNavigate: (page: WorkspacePage) => void;
  onLayoutChange: (layout: LayoutPreference) => void;
  onSidebarDrawerOpenChange: (open: boolean) => void;
  onAuxiliaryChange: (auxiliary: Auxiliary) => void;
  onOpenSettings: () => void;
  onOpenPalette: () => void;
  onNewTask: () => void;
  onOpenImport: (sourceId: string, projectPath?: string) => void;
  onPickWorkspace: () => void;
  onGo: (path: string, route: WorkspaceRoute) => void;
  onDeleteThread: (thread: ListedThread) => void;
  onCleanupWorktree: () => void;
  onCancelAgent: () => void;
  onStartAgent: () => void;
  workbenchState: WorkbenchState;
  sessions: Session[];
  /** The inbox behind the Focus Pulse badge (module-2-agents DESIGN §5), while it is open. */
  renderInbox?: (inbox: InboxRequest) => ReactNode;
};

export function WorkspaceChrome(props: WorkspaceChromeProps) {
  const { route, current, labels, workbenchState, ide } = props;
  const mode = workbenchState.mode;
  const agents = mode === "agents";
  const threadRoute = route.kind === "thread";
  const pageBarProps = { runtime: props.runtime, running: props.running, busy: props.busy, labels, onSetRoute: props.onSetRoute, onCleanupWorktree: props.onCleanupWorktree, onCancelAgent: props.onCancelAgent, onStartAgent: props.onStartAgent, workspaceGeneration: props.workspaceGeneration };
  const tab = activeTab(workbenchState.agents);
  // The inspector's toggle and ⌘I exist on its pages only: the new task and a session's conversation.
  const agentsInspectorPage = carriesInspector(route, useExecutionEnabled(props.workspaceGeneration));
  const attentionGroup = props.groups.find((group) => group.key === "attention");
  const announcement = useRunAnnouncement(props.groups);
  useModeFocus(mode);
  const chat = workbenchState.ide.chat;
  // Each area fails alone (DT-01d): the IDE's Agent panel, its side bar, the panel, the Agents main area.
  const agentPanel = bounded(labels.agentPanel, [chat.active], labels, props.agentPanel);
  // The checkout the IDE works on, as the command center and the status bar both show it.
  const ideCheckout = checkoutSegmentProps(props.place, ide, workbenchState, props.sessions);
  const terminalCheckout = useMemo(
    () => ({ key: ide.checkout.key, name: checkoutName(ide.checkout, labels), path: ide.checkout.key ? "" : props.workspace }),
    [ide.checkout, labels, props.workspace],
  );
  const specs = useInspectorSpecs(labels, props.locale);
  // Closing the docked panel while it holds the keyboard hands it to the editor, as VS Code does.
  const setAgentPanelOpen = (open: boolean) => {
    const inside = !open && document.activeElement?.closest(".agent-panel") != null;
    workbench.dispatch({ type: "chatPanel", open });
    if (inside) focusEditorGroup(workbenchState.ide.activeGroupId);
  };

  // The IDE's side is mounted the first time it comes forward, in that same render (no empty frame).
  const [ideSeen, setIdeSeen] = useState(mode === "ide");
  if (mode === "ide" && !ideSeen) setIdeSeen(true);

  // VS Code's activity bar: the current view's own button folds the side bar.
  const ideRail = (sidebarOpen: boolean) => (
    <ActivityBar
      view={workbenchState.ide.view}
      sideBarOpen={sidebarOpen}
      changes={ide.git.status?.files.length ?? 0}
      labels={labels}
      onSelect={(view) => (view === workbenchState.ide.view && sidebarOpen ? props.shell.current?.toggleSidebar() : ide.showView(view))}
      onOpenSettings={props.onOpenSettings}
    />
  );

  // Going somewhere from the sidebar closes the drawer it is in, in a narrow window.
  const leave = <A extends unknown[]>(go: (...args: A) => void) => (...args: A) => {
    props.onSidebarDrawerOpenChange(false);
    go(...args);
  };
  const agentsSidebar = (
    <Sidebar
      projects={props.projects}
      workspace={props.workspace}
      selectedSessionId={props.selectedSessionId}
      page={routePage(route)}
      composing={route.kind === "new-task"}
      settingsOpen={props.settingsOpen}
      plugins={props.plugins}
      pluginsLoading={props.pluginsLoading}
      locale={props.locale}
      labels={labels}
      onGo={leave(props.onGo)}
      onNewTask={leave(props.onNewTask)}
      onNavigate={leave(props.onNavigate)}
      onOpenImport={leave(props.onOpenImport)}
      onOpenSettings={leave(props.onOpenSettings)}
      onPickProject={leave(props.onPickWorkspace)}
      onRemoveProject={props.onRemoveRecentProject}
      onDelete={leave(props.onDeleteThread)}
    />
  );
  // The right-hand column in Agents: the inspector, or the changes, which stand beside a conversation only.
  const { view: auxiliaryView, open: auxiliaryOpen } = props.auxiliary;
  const changesAvailable = Boolean(current) && threadRoute && agentsInspectorPage;
  const showsChanges = auxiliaryView === "changes";
  const auxiliary = showsChanges ? (changesAvailable ? props.changes : undefined) : agentsInspectorPage ? props.inspector : undefined;
  const auxiliarySpec = showsChanges ? specs.changes : specs.inspector;
  const agentsLayout = showsChanges ? { ...props.layout, inspectorWidth: props.layout.changesWidth } : props.layout;
  const setAgentsLayout = (next: LayoutPreference) => props.onLayoutChange(showsChanges
    ? { ...next, changesWidth: next.inspectorWidth, inspectorWidth: props.layout.inspectorWidth } : next);
  const toggleAuxiliary = (view: Auxiliary["view"]) => props.onAuxiliaryChange({ view, open: view !== auxiliaryView || !auxiliaryOpen });

  return (
    <AppShell
      actionsRef={props.shell}
      tabs={agents ? (
        <WorkspaceTabs
          state={workbenchState.agents}
          groups={props.groups}
          sessions={props.sessions}
          selectedSessionId={props.selectedSessionId}
          running={props.running}
          workspace={props.workspace}
          labels={labels}
          onNew={props.onNewTask}
        />
      ) : undefined}
      pageBar={(size) => agents && threadRoute && current ? (
        <PageBar {...pageBarProps} route={route} size={size} current={current} parent={props.parent} />
      ) : null}
      panelLabelledBy={agents ? `tab-${workbenchState.agents.activeTabId}` : undefined}
      pageKey={`${props.workspaceGeneration}:${agents ? `tab-${tab.id}:${tab.ref.key}:${currentPosition(tab).view}`
        : `editor-${workbenchState.ide.groups.find((group) => group.id === workbenchState.ide.activeGroupId)?.activeEditorId}`}`}
      overlayPage={agents && props.workspace !== "" && route.kind === "settings"}
      overlays={props.overlays}
      statusBar={ideSeen ? <div className="ide-status-slot" hidden={agents}>{bounded(labels.ideStatusBar, [props.workspace], labels, (
        <IdeStatusBar
          shown={!agents}
          checkout={ideCheckout}
          activeGroupId={workbenchState.ide.activeGroupId}
          debugSession={props.ideDebug.program.selected}
          onShowDebug={() => ide.showView("debug")}
          labels={labels}
        />
      ))}</div> : undefined}
      announcement={announcement}
      labels={labels}
      layout={agents ? agentsLayout : ide.layout}
      onLayoutChange={agents ? setAgentsLayout : ide.setLayout}
      onLayoutReset={() => (agents ? props.onLayoutChange : ide.setLayout)(defaultLayoutPreference(mode))}
      layoutScope={mode}
      sidebarBounds={paneBounds(mode).sidebar}
      sidebarRevealRequest={ide.revealRequest}
      rail={agents ? undefined : ideRail}
      sidebar={(sidebarOpen) => (
        <ModeStack
          mode={mode}
          agents={agentsSidebar}
          ide={ideSeen ? bounded(labels.sidebar, [props.workspace, workbenchState.ide.view], labels, (
            <IdeSideBar key={props.workspace} workspace={props.workspace} name={props.place.name} state={workbenchState.ide} ide={ide} debug={props.ideDebug} debugLinks={props.debugLinks} debugAgents={props.debugAgents} shown={!agents && sidebarOpen} labels={labels} />
          )) : null}
        />
      )}
      inspector={agents ? auxiliary : agentPanel}
      inspectorSpec={agents ? auxiliarySpec : specs.agentPanel}
      inspectorOpen={agents ? auxiliaryOpen : chat.open}
      onInspectorOpenChange={agents ? (open) => props.onAuxiliaryChange({ view: auxiliaryView, open }) : setAgentPanelOpen}
      // The other workspace's column stays mounted behind (InspectorFrame): a switch back remounts and
      // re-reads nothing. The IDE's only once it has been in front.
      keptInspector={agents
        ? (ideSeen ? { mode: "ide", node: agentPanel, open: chat.open, width: ide.layout.inspectorWidth, spec: specs.agentPanel } : undefined)
        : { mode: "agents", node: auxiliary, open: Boolean(auxiliary) && auxiliaryOpen, width: agentsLayout.inspectorWidth, spec: auxiliarySpec }}
      bottom={props.panel.mounted ? bounded(labels.panelViews, [props.workspace, mode], labels, (
        <WorkspacePanel
          mode={mode}
          panel={props.panel}
          workspace={props.workspace}
          workspaceGeneration={props.workspaceGeneration}
          checkout={terminalCheckout}
          startTerminal={ide.endpoint.startTerminal}
          terminalTrust={props.terminalTrust}
          debug={props.ideDebug}
          labels={labels}
        />
      )) : null}
      bottomOpen={props.panel.open}
      onBottomOpenChange={props.panel.setOpen}
      bottomLabel={agents ? labels.terminal : labels.panelViews}
      resizeBottomLabel={labels.resizeTerminal}
      sidebarDrawerOpen={props.sidebarDrawerOpen}
      onSidebarDrawerOpenChange={props.onSidebarDrawerOpenChange}
      modeSwitch={(size) => (
        <TitleModeSwitch mode={mode} compact={size.narrow || (agents && props.settingsOpen)} labels={labels} attention={attentionGroup} renderInbox={props.renderInbox} />
      )}
      toolbar={(size, tabs, inspectorShowing) => (agents ? (
        <WorkspaceTopbar
          compact={size.compact}
          nav={(
            <TitleNav
              labels={labels}
              canGoBack={canGoBack(tab)}
              canGoForward={canGoForward(tab)}
              onBack={() => workbench.dispatch({ type: "back" })}
              onForward={() => workbench.dispatch({ type: "forward" })}
            />
          )}
          tabs={tabs}
          changesAvailable={changesAvailable}
          changesOpen={showsChanges && auxiliaryOpen}
          inspectorAvailable={agentsInspectorPage}
          inspectorOpen={!showsChanges && auxiliaryOpen}
          terminalOpen={props.panel.open}
          labels={labels}
          onOpenPalette={props.onOpenPalette}
          onToggleChanges={() => toggleAuxiliary("changes")}
          onToggleInspector={() => toggleAuxiliary("inspector")}
          onToggleTerminal={props.panel.toggleTerminal}
        />
      ) : (
        <IdeTopbar
          place={props.place}
          checkout={ideCheckout}
          terminalOpen={props.panel.open && props.panel.shown === "terminal"}
          agentPanelOpen={inspectorShowing}
          labels={labels}
          onQuickOpen={ide.openQuickOpen}
          onOpenPalette={props.onOpenPalette}
          onToggleTerminal={props.panel.toggleTerminal}
          onToggleAgentPanel={() => props.shell.current?.toggleInspector()}
        />
      ))}
    >
      <ModeStack
        mode={mode}
        focusable
        agents={bounded(labels.workspaceMain, [workbenchState.agents.activeTabId, props.selectedSessionId, route.kind], labels, props.children)}
        ide={ideSeen ? <EditorArea key={props.workspace} workspace={props.workspace} state={workbenchState.ide} ide={ide} debug={props.ideDebug} labels={labels} /> : null}
      />
    </AppShell>
  );
}
