import { lazy, Suspense, useRef, useState, type FormEvent, type MutableRefObject, type ReactNode } from "react";
import { sessionRuntime } from "../lib/session-runtime";
import type { ShellActions } from "../components/app-shell/AppShell";
import { AppShell } from "../components/app-shell/AppShell";
import { Rail } from "../components/app-shell/Rail";
import { TitleNav, WorkspaceTopbar } from "../components/app-shell/WorkspaceTopbar";
import { PageBar } from "../components/app-shell/PageBar";
import type { InspectorTab, PolicyCeiling } from "../components/inspector/inspector-types";
import { WorkspaceInspector } from "../components/inspector/WorkspaceInspector";
import { Sidebar, type SidebarGroup } from "../components/sidebar/Sidebar";
import { ThreadsSidebar } from "../components/sidebar/ThreadsSidebar";
// xterm and its CSS load as their own chunk, only after the terminal is first opened.
const TerminalPanel = lazy(() => import("../components/inspector/TerminalPanel"));
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import type { LayoutPreference } from "../lib/layout-preference";
import type {
  Health,
  LSPDiagnostic,
  LSPStatus,
  PluginInfo,
  RuntimeEvent,
  Session,
  SessionCheckpoint,
  SessionRuntime,
  SubagentNode,
} from "../types";
import { useRunAnnouncement } from "./hooks/useRunAnnouncement";
import { pickerPlaceholder, type ConfiguredModelOption } from "./model-selection";
import { routePage, type WorkspacePage, type WorkspaceRoute } from "./workspace-route";
import { WorkspaceTabs } from "./WorkspaceTabs";
import { activeTab, canGoBack, canGoForward } from "../workbench/store/reducer";
import { workbench } from "../workbench/store/store";
import type { WorkbenchState } from "../workbench/store/types";

type Policy = "read-only" | "workspace" | "full";

type Props = {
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
  /** Core's plugins, for the rail's pinned entries. */
  plugins: PluginInfo[];
  health?: Health;
  pressure: number;
  layout: LayoutPreference;
  sidebarDrawerOpen: boolean;
  inspectorOpen: boolean;
  inspectorTab: InspectorTab;
  settingsOpen: boolean;
  events: RuntimeEvent[];
  modelRef: string;
  configuredModels: ConfiguredModelOption[];
  policy: Policy;
  // The selected agent's permission ceiling, so the Run pane cannot offer a grant Core will cap.
  agentCeiling?: PolicyCeiling;
  maxSteps: number;
  command: string;
  lspCommand: string;
  lspArgs: string;
  lspLanguage: string;
  lspStatus: LSPStatus;
  lspDiagnosticPath: string;
  lspDiagnostics: LSPDiagnostic[];
  subagents: SubagentNode[];
  checkpoints: SessionCheckpoint[];
  running: boolean;
  busy: boolean;
  configKey: string;
  trusting: boolean;
  onSetRoute: (route: WorkspaceRoute) => void;
  onNavigate: (page: WorkspacePage) => void;
  onLayoutChange: (layout: LayoutPreference) => void;
  onSidebarDrawerOpenChange: (open: boolean) => void;
  onInspectorOpenChange: (open: boolean) => void;
  onInspectorTabChange: (tab: InspectorTab) => void;
  onOpenSettings: () => void;
  onOpenProviders: () => void;
  onOpenPalette: () => void;
  onNewTask: () => void;
  onOpenImport: (sourceId: string) => void;
  onPickWorkspace: () => void;
  onOpenWorkspace: (path: string) => void;
  onRenameSession: (sessionId: string, title: string) => void;
  onPinSession: (sessionId: string, pinned: boolean) => void;
  onArchiveSession: (sessionId: string, archived: boolean) => void;
  onDeleteSession: (sessionId: string) => void;
  onModelChange: (value: string) => void;
  onPolicyChange: (value: Policy) => void;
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
  onTrustWorkspace: () => void;
  onCleanupWorktree: () => void;
  onCancelAgent: () => void;
  onStartAgent: () => void;
  workbenchState: WorkbenchState;
  sessions: Session[];
};

export function WorkspaceChrome(props: Props) {
  const { route, current, labels, configuredModels, workbenchState } = props;
  const threadRoute = route.kind === "thread" || route.kind === "review";
  const pageBarProps = { runtime: props.runtime, running: props.running, busy: props.busy, labels, onSetRoute: props.onSetRoute, onCleanupWorktree: props.onCleanupWorktree, onCancelAgent: props.onCancelAgent, onStartAgent: props.onStartAgent };
  const tab = activeTab(workbenchState.agents);
  const page = routePage(route);
  const inspectorAvailable = route.kind === "thread" || route.kind === "new-task";
  const attention = props.groups.find((group) => group.key === "attention")?.sessions.length ?? 0;
  const worktrees = props.sessions.filter((session) => sessionRuntime(session, props.workspace).kind === "worktree").length;
  const closeDrawer = () => props.onSidebarDrawerOpenChange(false);
  const announcement = useRunAnnouncement(props.groups);

  // The terminal is mounted on first open and then kept (hidden when closed), so closing the panel
  // does not kill a running command. Closing returns focus to where it was before opening.
  const [terminalOpen, setTerminalOpenState] = useState(false);
  const [terminalMounted, setTerminalMounted] = useState(false);
  const focusBeforeTerminal = useRef<HTMLElement | null>(null);
  const setTerminalOpen = (open: boolean) => {
    if (open) {
      const active = document.activeElement;
      focusBeforeTerminal.current = active instanceof HTMLElement && active !== document.body ? active : null;
      setTerminalMounted(true);
    } else {
      const back = focusBeforeTerminal.current;
      focusBeforeTerminal.current = null;
      if (back?.isConnected) requestAnimationFrame(() => back.focus());
    }
    setTerminalOpenState(open);
  };

  const models = configuredModels.map((item) => ({
    value: item.ref,
    label: item.label,
    description: item.description,
    group: item.group,
    badge: item.missingSecret ? labels.missingProviderKey : item.isDefault ? labels.defaultModel : undefined,
    badgeTone: item.missingSecret ? "warning" as const : "default" as const,
  }));

  const rail = (
    <Rail
      page={page}
      settingsOpen={props.settingsOpen}
      attention={attention}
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

  const sidebar = (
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

  const inspector = inspectorAvailable ? (
    <WorkspaceInspector
      tab={props.inspectorTab}
      events={props.events}
      modelRef={props.modelRef}
      models={models}
      modelPlaceholder={pickerPlaceholder(props.modelRef, configuredModels, labels)}
      policy={props.policy}
      agentCeiling={props.agentCeiling}
      maxSteps={props.maxSteps}
      health={props.health}
      pressure={props.pressure}
      command={props.command}
      lspCommand={props.lspCommand}
      lspArgs={props.lspArgs}
      lspLanguage={props.lspLanguage}
      lspStatus={props.lspStatus}
      lspDiagnosticPath={props.lspDiagnosticPath}
      lspDiagnostics={props.lspDiagnostics}
      subagents={props.subagents}
      checkpoints={props.checkpoints}
      workspace={props.workspace}
      workspaceOpen={Boolean(props.workspace)}
      selectedSessionId={props.selectedSessionId}
      running={props.running}
      busy={props.busy}
      configKey={props.configKey}
      trusting={props.trusting}
      labels={labels}
      onTabChange={props.onInspectorTabChange}
      onClose={() => props.onInspectorOpenChange(false)}
      onModelChange={props.onModelChange}
      onOpenProviders={props.onOpenProviders}
      onPolicyChange={props.onPolicyChange}
      onMaxStepsChange={props.onMaxStepsChange}
      onCommandChange={props.onCommandChange}
      onLSPCommandChange={props.onLSPCommandChange}
      onLSPDiagnosticPathChange={props.onLSPDiagnosticPathChange}
      onRefreshLSPDiagnostics={props.onRefreshLSPDiagnostics}
      onLSPArgsChange={props.onLSPArgsChange}
      onLSPLanguageChange={props.onLSPLanguageChange}
      onStartLSP={props.onStartLSP}
      onStopLSP={props.onStopLSP}
      onOpenSubagent={props.onOpenSubagent}
      onRunShell={props.onRunShell}
      onTrustWorkspace={props.onTrustWorkspace}
    />
  ) : undefined;

  return (
    <AppShell
      actionsRef={props.shell}
      tabs={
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
      }
      pageBar={(size) => threadRoute && current ? (
        <PageBar {...pageBarProps} route={route} size={size} current={current} parent={props.parent} />
      ) : null}
      panelLabelledBy={`tab-${workbenchState.agents.activeTabId}`}
      overlayPage={props.workspace !== "" && route.kind === "settings"}
      overlays={props.overlays}
      announcement={announcement}
      labels={labels}
      layout={props.layout}
      onLayoutChange={props.onLayoutChange}
      rail={rail}
      sidebar={sidebar}
      inspector={inspector}
      inspectorOpen={props.inspectorOpen}
      onInspectorOpenChange={props.onInspectorOpenChange}
      bottom={terminalMounted ? (
        <Suspense fallback={<p className="tp-pane-muted files-note">{labels.terminalStarting}</p>}>
          <TerminalPanel
            workspace={props.workspace}
            workspaceOpen={Boolean(props.workspace)}
            visible={terminalOpen}
            onClose={() => setTerminalOpen(false)}
            labels={labels}
          />
        </Suspense>
      ) : null}
      bottomOpen={terminalOpen}
      onBottomOpenChange={setTerminalOpen}
      bottomLabel={labels.terminal}
      resizeBottomLabel={labels.resizeTerminal}
      sidebarDrawerOpen={props.sidebarDrawerOpen}
      onSidebarDrawerOpenChange={props.onSidebarDrawerOpenChange}
      onNewThread={page === "threads" ? props.onNewTask : undefined}
      lead={
        <TitleNav
          labels={labels}
          canGoBack={canGoBack(tab)}
          canGoForward={canGoForward(tab)}
          onBack={() => workbench.dispatch({ type: "back" })}
          onForward={() => workbench.dispatch({ type: "forward" })}
        />
      }
      toolbar={(_size, tabs) => (
        <WorkspaceTopbar
          tabs={tabs}
          inspectorAvailable={inspectorAvailable}
          inspectorOpen={props.inspectorOpen}
          terminalOpen={terminalOpen}
          labels={labels}
          onOpenPalette={props.onOpenPalette}
          onToggleInspector={() => props.onInspectorOpenChange(!props.inspectorOpen)}
          onToggleTerminal={() => setTerminalOpen(!terminalOpen)}
        />
      )}
    >
      {props.children}
    </AppShell>
  );
}
