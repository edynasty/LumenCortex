import type { ReactNode, Ref } from "react";
import { AgentsPage } from "../components/agents/AgentsPage";
import type { AppCopy } from "../lib/i18n/app-copy";
import { activeTab } from "../workbench/store/reducer";
import { workbench } from "../workbench/store/store";
import type { AgentPolicy, ConfigState, Delegation, RuntimeEvent } from "../types";
import { ConversationView } from "./ConversationView";
import type { AgentCatalogController } from "./hooks/useAgentCatalog";
import type { Conversation } from "./hooks/useConversation";
import { composerModelOptions } from "./model-selection";
import { WorkspaceReviewRoute } from "./WorkspaceReviewRoute";
import type { WorkspaceRoute } from "./workspace-route";

type Props = {
  route: WorkspaceRoute;
  /** Source Control / Context page bodies, built by WorkspaceView. */
  pageContent?: ReactNode;
  /** The Agents workspace's conversation: the open thread, or a new one. */
  conversation: Conversation;
  labels: AppCopy;
  workspace: string;
  config: ConfigState;
  agents: AgentCatalogController;
  trusting: boolean;
  policy: AgentPolicy;
  textareaRef: Ref<HTMLTextAreaElement>;
  // C3: the thread's runtime events, opening a child thread and the thread's delegation grant.
  events: RuntimeEvent[];
  onTrustWorkspace: () => void;
  onPolicyChange: (value: AgentPolicy) => void;
  onPickWorkspace: () => void;
  onOpenProviders: () => void;
  onOpenSession: (sessionId: string) => void;
  onDelegationChange: (sessionId: string, delegation: Delegation) => void;
};

export function WorkspaceRouteContent({
  route,
  pageContent,
  conversation,
  labels,
  workspace,
  config,
  agents,
  trusting,
  policy,
  textareaRef,
  events,
  onTrustWorkspace,
  onPolicyChange,
  onPickWorkspace,
  onOpenProviders,
  onOpenSession,
  onDelegationChange,
}: Props) {
  const current = conversation.session;

  if (route.kind === "scm" || route.kind === "context" || route.kind === "plugins") return <>{pageContent}</>;
  // The settings tab is shown by the settings host in the shell (WorkspaceLayers), not here.
  if (route.kind === "settings") return null;

  if (route.kind === "agents") {
    return (
      <AgentsPage
        labels={labels}
        agents={agents}
        models={composerModelOptions(conversation.pickerModels, labels)}
        recentModelRefs={conversation.recentModelRefs}
        effortOptions={conversation.effortOptions}
        onOpenProviders={onOpenProviders}
        prompt={{
          workspace,
          // The open thread adds its Task State block and worktree to the prompt Core describes.
          sessionId: current?.id ?? "",
          trusted: config.trusted,
          trusting,
          onTrust: onTrustWorkspace,
        }}
      />
    );
  }

  if (route.kind === "review" && current) {
    return (
      <WorkspaceReviewRoute
        session={current}
        runtime={conversation.runtime}
        busy={conversation.busy}
        running={conversation.running}
        labels={labels}
        onSendInstruction={conversation.sendReviewInstruction}
      />
    );
  }

  return (
    <ConversationView
      conversation={conversation}
      variant="page"
      labels={labels}
      workspace={workspace}
      config={config}
      trusting={trusting}
      policy={policy}
      events={events}
      textareaRef={textareaRef}
      newTitle={labels.newThreadTitle}
      newSubtitle={labels.newThreadSubtitle}
      onTrustWorkspace={onTrustWorkspace}
      onPolicyChange={onPolicyChange}
      onPickWorkspace={onPickWorkspace}
      onOpenProviders={onOpenProviders}
      onOpenSession={onOpenSession}
      onDelegationChange={onDelegationChange}
      // The tab that shows the missing thread is the active one; closing it is a store action.
      onCloseUnavailable={() => workbench.dispatch({ type: "close", tabId: activeTab(workbench.getState().agents).id })}
    />
  );
}
