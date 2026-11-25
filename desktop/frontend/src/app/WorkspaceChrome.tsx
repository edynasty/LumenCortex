/*
 * The project window: the Agents and IDE workspaces in one shell (docs/desktop-2.0/module-1-shell/
 * DESIGN.md §6). The furniture stays put (the rail column, the sidebar frame, the main sheet, the
 * bottom panel); a mode switch swaps what is in it. Both workspaces' sidebar bodies and main content
 * are stacked (ModeStack), so the one behind keeps its scroll, typed text and running work. The rail,
 * the title row and the layout (sidebar, inspector, panel) belong to the workspace in front; the
 * terminal is one per window and each workspace remembers whether its panel is open.
 */
import { lazy, Suspense, useMemo, useState, type MutableRefObject, type ReactNode } from "react";
import { sessionRuntime } from "../lib/session-runtime";
import type { ShellActions } from "../components/app-shell/AppShell";
import { AppShell } from "../components/app-shell/AppShell";
import { Rail } from "../components/app-shell/Rail";
import { TitleNav, WorkspaceTopbar } from "../components/app-shell/WorkspaceTopbar";
import { PageBar } from "../components/app-shell/PageBar";
import { ActivityBar } from "../components/ide/ActivityBar";
import { EditorArea } from "../components/ide/EditorArea";
import { IdeSideBar } from "../components/ide/IdeSideBar";
import { IdeTopbar } from "../components/ide/IdeTopbar";
import { Sidebar, type SidebarGroup } from "../components/sidebar/Sidebar";
import { ThreadsSidebar } from "../components/sidebar/ThreadsSidebar";
// xterm and its CSS load as their own chunk, only after the terminal is first opened.
const TerminalPanel = lazy(() => import("../components/inspector/TerminalPanel"));
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import type { LayoutPreference } from "../lib/layout-preference";
import type { PluginInfo, Session, SessionRuntime } from "../types";
import type { IdeController } from "./hooks/useIdeController";
import { useRunAnnouncement } from "./hooks/useRunAnnouncement";
import { useTerminalDock } from "./hooks/useTerminalDock";
import { routePage, type WorkspacePage, type WorkspaceRoute } from "./workspace-route";
import { WorkspaceTabs } from "./WorkspaceTabs";
import { keysFor } from "../workbench/commands/default-keybindings";
import { chordLabel } from "../workbench/commands/keymap";
import { ModeStack } from "../workbench/mode/ModeStack";
import { ModeSwitch } from "../workbench/mode/ModeSwitch";
import { useModeFocus } from "../workbench/mode/useModeFocus";
import { agentPulseItems, PULSE_ORDER, summarizePulse, type ModePulse } from "../workbench/pulse/focus-pulse";
import { activeTab, canGoBack, canGoForward } from "../workbench/store/reducer";
import { workbench } from "../workbench/store/store";
import type { WorkbenchState } from "../workbench/store/types";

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
  /** Core's plugins, for the rail's pinned entries. */
  plugins: PluginInfo[];
  layout: LayoutPreference;
  sidebarDrawerOpen: boolean;
  inspectorOpen: boolean;
  /** The Agents workspace's inspector (AgentsInspector); shown on the thread and new-task pages. */
  inspector: ReactNode;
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
};

const shortcut = (command: "workbench.mode.agents" | "workbench.mode.ide") => {
  const chord = keysFor(command)[0];
  return chord ? chordLabel(chord) : "";
};

export function WorkspaceChrome(props: WorkspaceChromeProps) {
  const { route, current, labels, workbenchState, ide } = props;
  const mode = workbenchState.mode;
  const agents = mode === "agents";
  const threadRoute = route.kind === "thread" || route.kind === "review";
  const pageBarProps = { runtime: props.runtime, running: props.running, busy: props.busy, labels, onSetRoute: props.onSetRoute, onCleanupWorktree: props.onCleanupWorktree, onCancelAgent: props.onCancelAgent, onStartAgent: props.onStartAgent };
  const tab = activeTab(workbenchState.agents);
  const page = routePage(route);
  const inspectorAvailable = agents && (route.kind === "thread" || route.kind === "new-task");
  const attentionGroup = props.groups.find((group) => group.key === "attention");
  const worktrees = props.sessions.filter((session) => sessionRuntime(session, props.workspace).kind === "worktree").length;
  const closeDrawer = () => props.onSidebarDrawerOpenChange(false);
  const announcement = useRunAnnouncement(props.groups);
  const terminal = useTerminalDock(mode);
  useModeFocus(mode);

  // The IDE's side is mounted the first time it comes forward, in that same render (no empty frame).
  const [ideSeen, setIdeSeen] = useState(mode === "ide");
  if (mode === "ide" && !ideSeen) setIdeSeen(true);

  // Focus Pulse: the Agents workspace's waiting threads are exactly the sidebar's "needs attention" list.
  const agentsPulse = useMemo(() => summarizePulse(agentPulseItems((attentionGroup?.sessions ?? []).map((thread) => ({
    id: thread.session.id, title: thread.title, status: thread.session.status, active: thread.active,
  }))), "agents"), [attentionGroup]);
  const pulseText = (pulse: ModePulse) => labels.modePulse(pulse.total, PULSE_ORDER
    .filter((kind) => pulse.counts[kind] > 0)
    .map((kind) => labels.pulseKinds[kind](pulse.counts[kind]))
    .join(labels.pulseJoin));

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
      changes={ide.checkout.status?.files.length ?? 0}
      labels={labels}
      onSelect={(view) => (view === workbenchState.ide.view && sidebarOpen ? props.shell.current?.toggleSidebar() : ide.showView(view))}
      onOpenSettings={props.onOpenSettings}
    />
  );

  const agentsSidebar = (
    <Sidebar
      label={page === "threads" ? labels.threadsPage : page === "scm" ? labels.sourceControl : page === "agents" ? labels.agentsPage : page === "plugins" ? labels.pluginsPage : labels.contextPage}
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
          selectedSessionId={route.kind === "thread" || route.kind === "review" ? props.selectedSessionId : ""}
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
          ide={ideSeen ? <IdeSideBar key={props.workspace} workspace={props.workspace} state={workbenchState.ide} ide={ide} shown={!agents && sidebarOpen} labels={labels} /> : null}
        />
      )}
      inspector={inspectorAvailable ? props.inspector : undefined}
      inspectorOpen={props.inspectorOpen}
      onInspectorOpenChange={props.onInspectorOpenChange}
      bottom={terminal.mounted ? (
        <Suspense fallback={<p className="tp-pane-muted files-note">{labels.terminalStarting}</p>}>
          <TerminalPanel
            workspace={props.workspace}
            workspaceOpen={Boolean(props.workspace)}
            visible={terminal.open}
            focusRequest={terminal.focusRequest}
            onClose={() => terminal.setOpen(false)}
            labels={labels}
          />
        </Suspense>
      ) : null}
      bottomOpen={terminal.open}
      onBottomOpenChange={terminal.setOpen}
      bottomLabel={labels.terminal}
      resizeBottomLabel={labels.resizeTerminal}
      sidebarDrawerOpen={props.sidebarDrawerOpen}
      onSidebarDrawerOpenChange={props.onSidebarDrawerOpenChange}
      modeSwitch={(size) => (
        <ModeSwitch
          mode={mode}
          compact={size.narrow}
          labels={{ group: labels.modeGroup, agents: labels.modeAgents, ide: labels.modeIde, pulse: pulseText }}
          shortcuts={{ agents: shortcut("workbench.mode.agents"), ide: shortcut("workbench.mode.ide") }}
          keyshortcuts={{ agents: "Control+Meta+1", ide: "Control+Meta+2" }}
          pulse={{ agents: agentsPulse }}
          onChange={(next) => workbench.dispatch({ type: "setMode", mode: next })}
        />
      )}
      toolbar={(size, tabs) => (agents ? (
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
          terminalOpen={terminal.open}
          labels={labels}
          onOpenPalette={props.onOpenPalette}
          onToggleInspector={() => props.onInspectorOpenChange(!props.inspectorOpen)}
          onToggleTerminal={() => terminal.setOpen(!terminal.open)}
        />
      ) : (
        <IdeTopbar
          workspace={props.workspace}
          terminalOpen={terminal.open}
          labels={labels}
          onQuickOpen={ide.openQuickOpen}
          onOpenPalette={props.onOpenPalette}
          onToggleTerminal={() => terminal.setOpen(!terminal.open)}
        />
      ))}
    >
      <ModeStack
        mode={mode}
        focusable
        agents={props.children}
        ide={ideSeen ? <EditorArea key={props.workspace} workspace={props.workspace} state={workbenchState.ide} ide={ide} labels={labels} /> : null}
      />
    </AppShell>
  );
}
