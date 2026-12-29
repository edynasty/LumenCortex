import { inheritedRole, samePrimary } from "../../app/agent-catalog";
import type { AgentEntry } from "../../types";
import type { useAgentTierRouting } from "../provider/useProviderSettingsController";

/** The provider package behind an agent's first model, which decides the service tiers it can choose. */
export function agentTierPackage(agent: AgentEntry, baseline: AgentEntry, routing: ReturnType<typeof useAgentTierRouting>, defaultModel: string) {
  if (!routing) return undefined;
  // A cleared active-source route has no firstModel. Never fall back to the
  // global override in that case: the running agent inherits the default.
  if (samePrimary(agent, baseline)) {
    return routing.packages.get((baseline.firstModel || defaultModel).split("/", 1)[0]);
  }
  const role = agent.role || inheritedRole(agent.id);
  const provider = agent.models?.[0]?.model.split("/", 1)[0]
    ?? (role === "@default" ? undefined : routing.roleProviders.get(role)) ?? defaultModel.split("/", 1)[0];
  return routing.packages.get(provider);
}
