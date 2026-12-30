import type { ReactNode } from "react";
import { useContextPage } from "../components/context/useContextPage";
import { useSourceControlPage } from "../components/scm/useSourceControlPage";
import { useSessionsPage } from "../components/sessions/useSessionsPage";
import type { WorktreeCleanupTarget } from "../components/worktree/WorktreeCleanupDialog";
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import type { HarnessDescriptor, Session } from "../types";
import type { AgentCatalogController } from "./hooks/useAgentCatalog";
import type { WorkspaceRoute } from "./workspace-route";
import type { AppNotice } from "./NoticeToast";
import type { UpdateSessions } from "../components/sessions/useSessionsBatch";

/** What the pages take from WorkspaceView, whose props include all of it. */
export type WorkspacePagesInput = {
  route: WorkspaceRoute;
  workspace: string;
  workspaceGeneration?: number;
  sessions: Session[];
  liveRevision?: number;
  activeRunIds: ReadonlySet<string>;
  catalog: AgentCatalogController;
  labels: AppCopy;
  locale: Locale;
  onSetRoute: (route: WorkspaceRoute) => void;
  onNewTask: () => void;
  onPickWorkspace: () => void;
  onError: (message: string) => void;
  onRenameSession: (sessionId: string, title: string) => void;
  onPinSession: (sessionId: string, pinned: boolean) => void;
  onArchiveSession: (sessionId: string, archived: boolean) => void;
  /** A batch from All Sessions: one Core update after another (module-2-agents DESIGN §3.8). */
  onUpdateSessions: UpdateSessions;
  onNotice: (notice: AppNotice | null) => void;
  onWorktreeCleanupTargetChange: (target: WorktreeCleanupTarget | null) => void;
};

type Pages = {
  content?: ReactNode;
  /** Sessions the delete dialog removed: All Sessions drops them from the pages it read. */
  onSessionsDeleted: (sessionIds: readonly string[], targetWorkspace?: string) => void;
};

/** What WorkspaceView adds to its props for them. */
type PageLinks = {
  harnesses?: HarnessDescriptor[];
  /** Opens a file in the IDE: in a thread's checkout, or in the project's. */
  onOpenFileInIde: (sessionId: string | undefined, path: string, line?: number) => void;
};

/**
 * The pages beside the conversations; the window's sidebar stays the projects'. Each page hook stays
 * mounted (and idle while its page is hidden) so its selection survives page switches; only the current
 * page is shown.
 */
export function useWorkspacePages(input: WorkspacePagesInput, { harnesses, onOpenFileInIde }: PageLinks): Pages {
  const { route, workspace, sessions, labels, locale, onError } = input;
  const openThread = (sessionId: string) => input.onSetRoute({ kind: "thread", sessionId });

  const context = useContextPage({
    enabled: route.kind === "context",
    workspace,
    sessions,
    labels,
    locale,
    onOpenThread: openThread,
    onError,
  });

  const allSessions = useSessionsPage({
    route,
    workspace,
    sessions,
    workspaceGeneration: input.workspaceGeneration,
    liveRevision: input.liveRevision,
    activeRunIds: input.activeRunIds,
    agents: input.catalog.agents,
    harnesses,
    labels,
    locale,
    onSetRoute: input.onSetRoute,
    onOpenThread: openThread,
    onNewTask: input.onNewTask,
    onRename: input.onRenameSession,
    onPin: input.onPinSession,
    onArchive: input.onArchiveSession,
    onUpdateSessions: input.onUpdateSessions,
    onNotice: input.onNotice,
    onDelete: (sessionId) => input.onWorktreeCleanupTargetChange({ mode: "delete", sessionId, workspace, workspaceGen: input.workspaceGeneration }),
  });

  const sourceControl = useSourceControlPage({
    onOpenFolder: input.onPickWorkspace,
    enabled: route.kind === "scm",
    workspace,
    sessions,
    activeRunIds: input.activeRunIds,
    checkout: route.kind === "scm" ? route.checkout : "main",
    labels,
    onSelectCheckout: (checkout) => input.onSetRoute({ kind: "scm", checkout }),
    onOpenThread: openThread,
    onOpenFileInIde,
    onCleanupWorktree: (target) => input.onWorktreeCleanupTargetChange({ ...target, workspace: target.workspace ?? workspace, workspaceGen: target.workspaceGen ?? input.workspaceGeneration }),
  });

  return { content: allSessions.content ?? sourceControl ?? context, onSessionsDeleted: allSessions.forget };
}
