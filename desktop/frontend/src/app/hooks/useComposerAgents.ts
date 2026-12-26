import type { ConfigState, Session } from "../../types";
import { sessionUI } from "../../lib/session-ui";
import type { AgentCatalogController } from "./useAgentCatalog";
import { useAgentSelection } from "./useAgentSelection";
import { useModelSelection } from "./useModelSelection";

type Options = {
  /** The window's agent catalog. */
  catalog: AgentCatalogController;
  config: Pick<ConfigState, "model">;
  /** The open thread, or undefined for a new conversation. */
  session: Session | undefined;
  sessionId: string;
  /** The model the user last chose, already checked against the configured models. */
  preferred?: string;
};

/**
 * A composer's agent and model wiring. The selection is what Core will run, and the model chip shows
 * the same resolution (internal/agent/policy.go ResolveModelRef): the user's pick, the thread's pin,
 * the selected agent's first model, then the configured default. A child thread keeps the agent Core
 * pinned, so it is shown and never sent.
 */
export function useComposerAgents({ catalog, config, session, sessionId, preferred }: Options) {
  const agent = useAgentSelection({
    catalog,
    sessionId,
    pinnedAgent: session?.agent,
    isChild: Boolean(session && sessionUI(session).parentSessionId),
    onAgentSelected: () => resetModelChoice(),
  });
  const { modelRef, selectModel, resetModelChoice, agentModelRef } = useModelSelection({
    config,
    session,
    sessionId,
    preferred,
    // The editable global list may be shadowed or explicitly cleared by the active source.
    agentFirst: agent.selected?.firstModel,
    agentSwitched: Boolean(session?.agent && session.agent !== agent.agentId),
  });
  return { agent, modelRef, selectModel, resetModelChoice, agentModelRef };
}
