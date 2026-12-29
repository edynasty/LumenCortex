// What App hands the workspace view: the window's state and the actions that change it.
import type { FormEvent, Ref } from "react";
import type { InspectorTab } from "../components/inspector/inspector-types";
import type { OmpImportSheet } from "./hooks/useWorkspaceController";
import type { LSPDiagnosticState } from "./hooks/useLSPController";
import type { ThreadGroup } from "../lib/thread-groups";
import type { WorktreeCleanupTarget } from "../components/worktree/WorktreeCleanupDialog";
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import type { LayoutPreference } from "../lib/layout-preference";
import type { LSPWorkspaceStatus } from "../lib/lsp-status";
import type { ThemePreference } from "../lib/theme";
import type { AgentPolicy, ConfigState, Delegation, Health, LSPDiagnostic, RuntimeEvent, Session } from "../types";
import type { InspectorSubject } from "./hooks/useInspectorSubject";
import type { AgentCatalogController } from "./hooks/useAgentCatalog";
import type { Conversation } from "./hooks/useConversation";
import type { ConfiguredModelOption } from "./model-selection";
import type { WorkspacePagesInput } from "./useWorkspacePages";
import type { SettingsState } from "./useWorkspaceCommands";
import type { WorkspaceRoute } from "./workspace-route";
import type { WorkbenchState } from "../workbench/store/types";
import type { AppNotice } from "./NoticeToast";
import type { Projects } from "./hooks/useProjects";
import type { Auxiliary } from "./inspector-specs";
import type { ListedThread } from "../lib/projects";

export type WorkspaceViewProps = WorkspacePagesInput & {
  route: WorkspaceRoute;
  /** The Agents workspace's conversation: its open thread, or a new one. */
  conversation: Conversation;
  /** The IDE Agent panel's conversation (docs/desktop-2.0/module-3-ide/DESIGN.md §3). */
  panel: Conversation;
  parent?: Session;
  locale: Locale;
  labels: AppCopy;
  themePreference: ThemePreference;
  workspace: string;
  sessions: Session[];
  activeRunIds: ReadonlySet<string>;
  groups: ThreadGroup[];
  recentProjects: string[];
  /** Recent projects whose directory no longer exists; greyed and removable. */
  missingProjects: string[];
  onRemoveRecentProject: (path: string) => void;
  /** The projects the sidebar lists, with their threads. */
  projects: Projects;
  selectedSessionId: string;
  health?: Health;
  pressure: number;
  layout: LayoutPreference;
  sidebarDrawerOpen: boolean;
  auxiliary: Auxiliary;
  inspectorTab: InspectorTab;
  settings: SettingsState;
  paletteOpen: boolean;
  /** The Agents conversation's runtime events; the panel's are `panelEvents`. */
  events: RuntimeEvent[];
  panelEvents: RuntimeEvent[];
  /** What the Agents inspector shows (DESIGN §8 of module 2), and that session's runtime events. */
  inspectorSubject: InspectorSubject;
  inspectorEvents: RuntimeEvent[];
  config: ConfigState;
  configError?: string;
  catalog: AgentCatalogController;
  trusting: boolean;
  configuredModels: ConfiguredModelOption[];
  maxSteps: number;
  policy: AgentPolicy;
  command: string;
  lspCommand: string;
  lspArgs: string;
  lspLanguage: string;
  lspStatus: LSPWorkspaceStatus;
  lspDiagnosticPath: string;
  lspDiagnostics: LSPDiagnostic[];
  /** What the last diagnostics read established (DESK-W3 LSP): not running, not published, stale or clean. */
  lspDiagnosticsState?: LSPDiagnosticState;
  busy: boolean;
  worktreeCleanupTarget: WorktreeCleanupTarget | null;
  error: string;
  notice: AppNotice | null;
  ompImport: OmpImportSheet;
  textareaRef: Ref<HTMLTextAreaElement>;
  panelTextareaRef: Ref<HTMLTextAreaElement>;
  workbenchState: WorkbenchState;
  onSetRoute: (route: WorkspaceRoute) => void;
  onLayoutChange: (layout: LayoutPreference) => void;
  onSidebarDrawerOpenChange: (open: boolean) => void;
  onAuxiliaryChange: (auxiliary: Auxiliary) => void;
  onInspectorTabChange: (tab: InspectorTab) => void;
  onSettingsChange: (settings: SettingsState) => void;
  onPaletteOpenChange: (open: boolean) => void;
  onWorktreeCleanupTargetChange: (target: WorktreeCleanupTarget | null) => void;
  onWorktreeCleanupCompleted: (deletedSessionIds: string[], completedWorkspace?: string) => void;
  onNewTask: () => void;
  /** Moves the conversation being written to a folder the user picks. */
  onNewTaskInFolder: () => void;
  onNewPanelConversation: () => void;
  onAskAgent: () => boolean;
  onFocusComposer: () => boolean;
  onPickModel: () => boolean;
  onPickWorkspace: () => void;
  onOpenWorkspace: (path: string) => void;
  /** A place in any listed project, which is opened for it. */
  onGo: (path: string, route: WorkspaceRoute) => void;
  /** Starts a thread's delete confirmation, in its own project. */
  onDeleteThread: (thread: ListedThread) => void;
  /** Creates the conversation program debugging hangs under (module-4-debug DESIGN §3.2); its id. */
  onCreateDebugConversation: () => Promise<string>;
  // onRenameSession, onPinSession, onArchiveSession, onUpdateSessions and onNotice: WorkspacePagesInput.
  onLocaleChange: (locale: Locale) => void;
  onThemePreferenceChange: (theme: ThemePreference) => void;
  onConfigChanged: () => void;
  onDaemonRestarted?: () => Promise<void>;
  onTrustWorkspace: () => void;
  /** Answers "" once the project is trusted, else why it is not: a refused terminal says it in place. */
  onTrustFromTerminal: () => Promise<string>;
  onError: (message: string) => void;
  onClearError: () => void;
  onPolicyChange: (value: AgentPolicy) => void;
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
  /** Runs a shell command in a session's checkout (the inspector's subject). */
  onRunShell: (event: FormEvent<HTMLFormElement>, sessionId: string) => void;
  onDelegationChange: (sessionId: string, delegation: Delegation) => void;
  /** Re-reads authoritative workspace and session state after a gate approval or unknown Start (SR-05). */
  onReconcileWorkspaceState?: (sessionId: string) => Promise<void>;
};
