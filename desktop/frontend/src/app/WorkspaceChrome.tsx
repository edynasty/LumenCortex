/*
 * The project window: the Agents and IDE workspaces in one shell (docs/desktop-2.0/module-1-shell/
 * DESIGN.md §6). The furniture stays put (the rail column, the sidebar frame, the main sheet, the
 * right-hand column, the bottom panel); a mode switch swaps what is in it. Both workspaces' sidebar
 * bodies and main content are stacked (ModeStack), so the one behind keeps its scroll, typed text and
 * running work. The rail, the title row and the layout (sidebar, right column, panel) belong to the
 * workspace in front: the right column is the inspector in Agents and the Agent panel in the IDE
 * (module-3-ide/DESIGN.md §3). The terminal is one per window and each workspace remembers whether its
 * panel is open; the IDE's panel also holds the Debug Console (WorkspacePanel).
 */
import { useMemo, useState, type MutableRefObject, type ReactNode } from "react";
import { sessionRuntime } from "../lib/session-runtime";
import { sessionUI } from "../lib/session-ui";
import { checkoutName } from "../components/ide/checkout-endpoint";
import type { ShellActions } from "../components/app-shell/AppShell";
import { AGENT_PANEL_DOCK_MIN, AppShell, INSPECTOR_DOCK_MIN } from "../components/app-shell/AppShell";
import { IDE_MAIN_MIN } from "../components/app-shell/pane-widths";
import type { InspectorSpec } from "../components/app-shell/inspector-column";
import { Rail } from "../components/app-shell/Rail";
import { TitleNav, WorkspaceTopbar } from "../components/app-shell/WorkspaceTopbar";
import { PageBar } from "../components/app-shell/PageBar";
import { ActivityBar } from "../components/ide/ActivityBar";
import { EditorArea, focusEditorGroup } from "../components/ide/EditorArea";
import { IdeSideBar } from "../components/ide/IdeSideBar";
import type { DebugAgentRuns } from "../components/ide/debug/DebugAgents";
import type { DebugLinks } from "../components/ide/debug/DebugView";
import type { IdeDebug } from "../components/ide/debug/useIdeDebug";
import { IdeTopbar } from "../components/ide/IdeTopbar";
import { Sidebar, type SidebarGroup } from "../components/sidebar/Sidebar";
import { ThreadsSidebar } from "../components/sidebar/ThreadsSidebar";
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import { AGENT_PANEL_WIDTH, INSPECTOR_WIDTH, type LayoutPreference } from "../lib/layout-preference";
import type { PluginInfo, Session, SessionRuntime } from "../types";
import type { IdeController } from "./hooks/useIdeController";
import { openSessions } from "./hooks/useTether";
import { useRunAnnouncement } from "./hooks/useRunAnnouncement";
import type { PanelDock } from "./hooks/usePanelDock";
import { WorkspacePanel } from "./WorkspacePanel";
import { carriesInspector, routePage, type WorkspacePage, type WorkspaceRoute } from "./workspace-route";
import { useExecutionEnabled } from "../lib/execution-capability";
import { WorkspaceTabs } from "./WorkspaceTabs";
import { ModeStack } from "../workbench/mode/ModeStack";
import { TitleModeSwitch, type InboxRequest } from "./TitleModeSwitch";
import { useModeFocus } from "../workbench/mode/useModeFocus";
import { activeTab, canGoBack, canGoForward } from "../workbench/store/reducer";
import { workbench } from "../workbench/store/store";
import type { WorkbenchState } from "../workbench/store/types";
import { ContributionBoundary } from "../components/primitives/ContributionBoundary";

export type WorkspaceChromeProps = {
  children: ReactNode;
  /** The Source Control / Context sidebar bodies; the Threads body is built here. */
  pageSidebar?: ReactNode;
  /** Window-level layers (settings sheet, palette, dialogs) rendered inside the window container. */
  overlays: ReactNode;
  route: WorkspaceRoute;
  current?: Session;
  parent?: Session;
  runtime: SessionRuntime;
  locale: Locale;
  labels: AppCopy;
  workspace: string;
  groups: SidebarGroup[];
  recentProjects: string[];
  missingProjects: string[];
  onRemoveRecentProject: (path: string) => void;
  selectedSessionId: string;
  shell: MutableRefObject<ShellActions | null>;
  /** The IDE workspace's state and actions. */
  ide: IdeController;
  /** The IDE's program debugging: Run and Debug, the gutters, the debug toolbar and the Debug Console show it. */
  ideDebug: IdeDebug;
  /** The bottom panel: the terminal, and in the IDE the Debug Console (held by WorkspaceView for the keys). */
  panel: PanelDock;
  /** What Run and Debug reaches outside the IDE: the Agent panel, Settings, the project, Core. */
  debugLinks: DebugLinks;
  /** The project's runs in progress, for Run and Debug's Agents part (module-4-debug DESIGN §3.13). */
  debugAgents: DebugAgentRuns;
  /** Core's plugins, for the rail's pinned entries. */
  plugins: PluginInfo[];
  layout: LayoutPreference;
  sidebarDrawerOpen: boolean;
  inspectorOpen: boolean;
  /** The Agents workspace's inspector (AgentsInspector); shown on the thread and new-task pages. */
  inspector: ReactNode;
  /** The IDE workspace's Agent panel (AgentPanel): its right-hand column. */
  agentPanel: ReactNode;
  settingsOpen: boolean;
  running: boolean;
  busy: boolean;
  onSetRoute: (route: WorkspaceRoute) => void;
  onNavigate: (page: WorkspacePage) => void;
  onLayoutChange: (layout: LayoutPreference) => void;
  onSidebarDrawerOpenChange: (open: boolean) => void;
  onInspectorOpenChange: (open: boolean) => void;
  onOpenSettings: () => void;
  onOpenPalette: () => void;
  onNewTask: () => void;
  onOpenImport: (sourceId: string) => void;
  onPickWorkspace: () => void;
  onOpenWorkspace: (path: string) => void;
  onRenameSession: (sessionId: string, title: string) => void;
  onPinSession: (sessionId: string, pinned: boolean) => void;
  onArchiveSession: (sessionId: string, archived: boolean) => void;
  onDeleteSession: (sessionId: string) => void;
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
  const pageBarProps = { runtime: props.runtime, running: props.running, busy: props.busy, labels, onSetRoute: props.onSetRoute, onCleanupWorktree: props.onCleanupWorktree, onCancelAgent: props.onCancelAgent, onStartAgent: props.onStartAgent };
  const tab = activeTab(workbenchState.agents);
  const page = routePage(route);
  // The inspector's toggle and ⌘I exist on its pages only: the new task and a session's conversation.
  const agentsInspectorPage = carriesInspector(route, useExecutionEnabled());
  const inspectorAvailable = agents && agentsInspectorPage;
  const attentionGroup = props.groups.find((group) => group.key === "attention");
  const worktrees = props.sessions.filter((session) => sessionRuntime(session, props.workspace).kind === "worktree").length;
  const closeDrawer = () => props.onSidebarDrawerOpenChange(false);
  const announcement = useRunAnnouncement(props.groups);
  useModeFocus(mode);
  const chat = workbenchState.ide.chat;
  // The IDE's Agent panel fails alone: the editors beside it keep working (DT-01d).
  const agentPanel = (
    <ContributionBoundary region={labels.agentPanel} resetKeys={[chat.active]} labels={labels}>
      {props.agentPanel}
    </ContributionBoundary>
  );
  // The IDE's checkout as the title row, the terminal and the checkout menu name it (module-3-ide §4.7).
  const sessionTitle = (sessionId: string) => {
    const session = props.sessions.find((candidate) => candidate.id === sessionId);
    return session ? sessionUI(session).title : sessionId.slice(0, 8);
  };
  const terminalCheckout = useMemo(
    () => ({ key: ide.checkout.key, name: checkoutName(ide.checkout, labels), path: ide.checkout.key || props.workspace }),
    [ide.checkout, labels, props.workspace],
  );
  // The panel's open state is remembered per project (`ide.chat.open`); in a window too narrow to dock
  // it, it opens as a drawer only when asked for (InspectorSpec.remembered).
  const agentPanelSpec = useMemo<InspectorSpec>(
    () => ({ bounds: AGENT_PANEL_WIDTH, dockMin: AGENT_PANEL_DOCK_MIN, mainMin: IDE_MAIN_MIN, label: labels.agentPanel, resizeLabel: labels.resizeAgentPanel, remembered: true }),
    [labels],
  );
  const agentsInspectorSpec = useMemo<InspectorSpec>(
    () => ({ bounds: INSPECTOR_WIDTH, dockMin: INSPECTOR_DOCK_MIN, label: labels.inspector, resizeLabel: labels.resizeInspector }),
    [labels],
  );
  // Closing the docked panel while it holds the keyboard hands it to the editor, as VS Code does.
  const setAgentPanelOpen = (open: boolean) => {
    const inside = !open && document.activeElement?.closest(".agent-panel") != null;
    workbench.dispatch({ type: "chatPanel", open });
    if (inside) focusEditorGroup(workbenchState.ide.activeGroupId);
  };

  // The IDE's side is mounted the first time it comes forward, in that same render (no empty frame).
  const [ideSeen, setIdeSeen] = useState(mode === "ide");
  if (mode === "ide" && !ideSeen) setIdeSeen(true);

  const agentsRail = (
    <Rail
      page={page}
      settingsOpen={props.settingsOpen}
      attention={attentionGroup?.sessions.length ?? 0}
      worktrees={worktrees}
      plugins={props.plugins}
      labels={labels}
      onNavigate={(next) => {
        // The current page's own button folds the sidebar, as the rail's second click does in most apps.
        if (next === page && !props.settingsOpen) {
          props.shell.current?.toggleSidebar();
          return;
        }
        closeDrawer();
        props.onNavigate(next);
      }}
      onOpenSettings={() => {
        closeDrawer();
        props.onOpenSettings();
      }}
      onOpenImport={(sourceId) => {
        closeDrawer();
        props.onOpenImport(sourceId);
      }}
    />
  );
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

  const agentsSidebar = (
    <Sidebar
      label={page === "threads" ? labels.threadsPage : page === "scm" ? labels.sourceControl : labels.contextPage}
      workspace={props.workspace}
      recentProjects={props.recentProjects}
      missingProjects={props.missingProjects}
      onRemoveRecentProject={props.onRemoveRecentProject}
      labels={labels}
      onPickWorkspace={props.onPickWorkspace}
      onOpenWorkspace={props.onOpenWorkspace}
    >
      {page === "threads" ? (
        <ThreadsSidebar
          groups={props.groups}
          selectedSessionId={route.kind === "thread" ? props.selectedSessionId : ""}
          composing={route.kind === "new-task"}
          locale={props.locale}
          labels={labels}
          onNewTask={() => {
            closeDrawer();
            props.onNewTask();
          }}
          onSelectSession={(sessionId) => {
            closeDrawer();
            props.onSetRoute({ kind: "thread", sessionId });
          }}
          onRenameSession={props.onRenameSession}
          onPinSession={props.onPinSession}
          onArchiveSession={props.onArchiveSession}
          onDeleteSession={props.onDeleteSession}
        />
      ) : props.pageSidebar}
    </Sidebar>
  );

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
      overlayPage={agents && props.workspace !== "" && route.kind === "settings"}
      overlays={props.overlays}
      announcement={announcement}
      labels={labels}
      layout={agents ? props.layout : ide.layout}
      onLayoutChange={agents ? props.onLayoutChange : ide.setLayout}
      layoutScope={mode}
      sidebarRevealRequest={ide.revealRequest}
      rail={agents ? agentsRail : ideRail}
      sidebar={(sidebarOpen) => (
        <ModeStack
          mode={mode}
          agents={agentsSidebar}
          ide={ideSeen ? (
            <ContributionBoundary region={labels.sidebar} resetKeys={[props.workspace, workbenchState.ide.view]} labels={labels}>
              <IdeSideBar key={props.workspace} workspace={props.workspace} state={workbenchState.ide} ide={ide} debug={props.ideDebug} debugLinks={props.debugLinks} debugAgents={props.debugAgents} shown={!agents && sidebarOpen} labels={labels} />
            </ContributionBoundary>
          ) : null}
        />
      )}
      inspector={agents ? (inspectorAvailable ? props.inspector : undefined) : agentPanel}
      inspectorSpec={agents ? agentsInspectorSpec : agentPanelSpec}
      inspectorOpen={agents ? props.inspectorOpen : chat.open}
      onInspectorOpenChange={agents ? props.onInspectorOpenChange : setAgentPanelOpen}
      // The other workspace's column stays mounted behind (InspectorFrame): a switch back remounts and
      // re-reads nothing. The IDE's only once it has been in front.
      keptInspector={agents
        ? (ideSeen ? { mode: "ide", node: agentPanel, open: chat.open, width: ide.layout.inspectorWidth, spec: agentPanelSpec } : undefined)
        : { mode: "agents", node: props.inspector, open: agentsInspectorPage && props.inspectorOpen, width: props.layout.inspectorWidth, spec: agentsInspectorSpec }}
      bottom={props.panel.mounted ? (
        <ContributionBoundary region={labels.panelViews} resetKeys={[props.workspace, mode]} labels={labels}>
        <WorkspacePanel
          mode={mode}
          panel={props.panel}
          workspace={props.workspace}
          checkout={terminalCheckout}
          startTerminal={ide.endpoint.startTerminal}
          debug={props.ideDebug}
          labels={labels}
        />
        </ContributionBoundary>
      ) : null}
      bottomOpen={props.panel.open}
      onBottomOpenChange={props.panel.setOpen}
      bottomLabel={agents ? labels.terminal : labels.panelViews}
      resizeBottomLabel={labels.resizeTerminal}
      sidebarDrawerOpen={props.sidebarDrawerOpen}
      onSidebarDrawerOpenChange={props.onSidebarDrawerOpenChange}
      modeSwitch={(size) => (
        <TitleModeSwitch mode={mode} compact={size.narrow} labels={labels} attention={attentionGroup} renderInbox={props.renderInbox} />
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
          inspectorAvailable={inspectorAvailable}
          inspectorOpen={props.inspectorOpen}
          terminalOpen={props.panel.open}
          labels={labels}
          onOpenPalette={props.onOpenPalette}
          onToggleInspector={() => props.onInspectorOpenChange(!props.inspectorOpen)}
          onToggleTerminal={props.panel.toggleTerminal}
        />
      ) : (
        <IdeTopbar
          workspace={props.workspace}
          checkout={{
            checkout: ide.checkout,
            tether: workbenchState.ide.tether,
            error: ide.tether.error,
            sessionIds: openSessions(workbenchState),
            sessionTitle,
            onPin: ide.pin,
          }}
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
        agents={(
          <ContributionBoundary region={labels.workspaceMain} resetKeys={[workbenchState.agents.activeTabId, props.selectedSessionId, route.kind]} labels={labels}>
            {props.children}
          </ContributionBoundary>
        )}
        ide={ideSeen ? <EditorArea key={props.workspace} workspace={props.workspace} state={workbenchState.ide} ide={ide} debug={props.ideDebug} labels={labels} /> : null}
      />
    </AppShell>
  );
}
