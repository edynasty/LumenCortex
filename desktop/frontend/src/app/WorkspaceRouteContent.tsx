import type { ReactNode, Ref } from "react";
import type { SettingsPane } from "../components/settings/SettingsView";
import type { AppCopy } from "../lib/i18n/app-copy";
import type { Place } from "../lib/projects";
import { activeTab } from "../workbench/store/reducer";
import { workbench } from "../workbench/store/store";
import type { AgentPolicy, ConfigState, Delegation, RuntimeEvent } from "../types";
import { ConversationView } from "./ConversationView";
import type { Conversation } from "./hooks/useConversation";
import { isExternal } from "./hooks/useHarness";
import { WorkspaceReviewRoute } from "./WorkspaceReviewRoute";
import { shownThreadView, type WorkspaceRoute } from "./workspace-route";
import { TimelineView } from "../components/timeline/TimelineView";
import { ExecutionNotebookWorkspace } from "../components/notebook/ExecutionNotebookWorkspace";
import { useExecutionEnabled } from "../lib/execution-capability";
import type { EditorSelectionQuote } from "./hooks/useEditorSelectionQuotes";

type Props = {
  route: WorkspaceRoute;
  /** Source Control / Context page bodies, built by WorkspaceView. */
  pageContent?: ReactNode;
  /** The Agents home page's sections under the new-conversation composer; null when there are none. */
  homeSections?: ReactNode;
  /** The new conversation's project picker. */
  homeProject?: ReactNode;
  /** The Agents workspace's conversation: the open thread, or a new one. */
  conversation: Conversation;
  labels: AppCopy;
  workspace: string;
  /** Where the conversation runs; a new one's may still be being opened. */
  place: Place;
  workspaceGeneration?: number;
  config: ConfigState;
  trusting: boolean;
  policy: AgentPolicy;
  textareaRef: Ref<HTMLTextAreaElement>;
  // C3: the thread's runtime events, opening a child thread and the thread's delegation grant.
  events: RuntimeEvent[];
  onTrustWorkspace: () => void;
  onPolicyChange: (value: AgentPolicy) => void;
  /** Settings on a pane: the composer's model and agent menus end with a way there. */
  onOpenSettings: (pane: SettingsPane) => void;
  onOpenSession: (sessionId: string) => void;
  onDelegationChange: (sessionId: string, delegation: Delegation) => void;
  /**
   * Opens the Inspector's checks page for the thread in front. Absent while the Inspector is pinned to
   * another session, whose checks it would show; the chip is plain text then.
   */
  onOpenChecks?: () => void;
  onOpenContext?: () => void;
  onJumpToQuote?: (quote: EditorSelectionQuote) => void;
  /** Opens a file of the session's checkout in the IDE (the Changes view, CP-F09). */
  onOpenFileInIde?: (sessionId: string, path: string, line?: number) => void;
  /** Shows what the thread changed beside it, at a file when one is named. */
  onOpenChanges?: (sessionId: string, path?: string) => void;
  onOpenInIde?: (sessionId: string) => void;
};

export function WorkspaceRouteContent({
  route,
  pageContent,
  homeSections,
  homeProject,
  conversation,
  labels,
  workspace,
  place,
  workspaceGeneration,
  config,
  trusting,
  policy,
  textareaRef,
  events,
  onTrustWorkspace,
  onPolicyChange,
  onOpenSettings,
  onOpenSession,
  onDelegationChange,
  onOpenChecks,
  onOpenContext,
  onJumpToQuote,
  onOpenFileInIde,
  onOpenChanges,
  onOpenInIde,
}: Props) {
  const current = conversation.session;
  const view = shownThreadView(route, useExecutionEnabled(workspaceGeneration));

  if (route.kind === "sessions" || route.kind === "scm" || route.kind === "context" || route.kind === "muse") return <>{pageContent}</>;
  // The settings tab is shown by the settings host in the shell (WorkspaceLayers), not here.
  if (route.kind === "settings") return null;

  // The timeline and the notebook read Core by the route's session; until the conversation has loaded
  // that session (or when it is unavailable) the conversation view shows the loading or unavailable state.
  if (!isExternal(current) && route.kind === "thread" && current?.id === route.sessionId && view === "timeline") {
    return (
      <TimelineView
        key={`${workspace}\0${workspaceGeneration ?? 0}\0${route.sessionId}`}
        rootSessionId={route.sessionId}
        workspace={workspace}
        workspaceGeneration={workspaceGeneration}
        labels={labels}
        onOpenSession={onOpenSession}
      />
    );
  }

  // The Notebook view (module-2-agents DESIGN §15): only while Core's execution runtimes are on.
  if (!isExternal(current) && route.kind === "thread" && current?.id === route.sessionId && view === "notebook") {
    return <ExecutionNotebookWorkspace key={`${workspace}\0${workspaceGeneration ?? 0}\0${route.sessionId}`} sessionId={route.sessionId} labels={labels} events={events} />;
  }

  if (route.kind === "thread" && current && view === "changes") {
    return (
      <WorkspaceReviewRoute
        key={`${workspace}\0${workspaceGeneration ?? 0}`}
        session={current}
        runtime={conversation.runtime}
        busy={conversation.busy}
        running={conversation.running}
        labels={labels}
        sendBlocked={conversation.harnessBlocked}
        onSendInstruction={conversation.sendReviewInstruction}
        onOpenInIde={onOpenFileInIde ? (path, line) => onOpenFileInIde(current.id, path, line) : undefined}
      />
    );
  }

  return (
    <ConversationView
      conversation={conversation}
      variant="page"
      labels={labels}
      place={place}
      config={config}
      trusting={trusting}
      policy={policy}
      events={events}
      textareaRef={textareaRef}
      newTitle={labels.newThreadTitle}
      newSubtitle={labels.newThreadSubtitle}
      newProject={homeProject}
      newSections={homeSections}
      onTrustWorkspace={onTrustWorkspace}
      onPolicyChange={onPolicyChange}
      onOpenSettings={onOpenSettings}
      onOpenSession={onOpenSession}
      onDelegationChange={onDelegationChange}
      onOpenChecks={onOpenChecks}
      onOpenContext={onOpenContext}
      onJumpToQuote={onJumpToQuote}
      onOpenChanges={onOpenChanges}
      onOpenInIde={onOpenInIde}
      // The tab that shows the missing thread is the active one; closing it is a store action.
      onCloseUnavailable={() => workbench.dispatch({ type: "close", tabId: activeTab(workbench.getState().agents).id })}
    />
  );
}
