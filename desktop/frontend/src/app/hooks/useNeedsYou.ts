import { useCallback, useMemo } from "react";
import { needsYouEntries, sessionEntries } from "../../components/sessions/sessions-model";
import { useGateApprovals } from "../../components/sessions/useGateApprovals";
import { sessionUI } from "../../lib/session-ui";
import type { AgentPolicy, Session } from "../../types";
import { buildAgentConfig } from "../agent-config";

/**
 * What needs you, for the inbox and the home page's rows (module-2-agents DESIGN §5): the sessions in
 * the Focus Pulse's order, their titles (a child's row names its parent), and approving their gates.
 * A run continued from a row keeps the session's pinned agent and model, takes the policy and step
 * limit the person set in the composer and the session's own delegation, and leaves the effort to
 * Core's default.
 */
export function useNeedsYou(
  sessions: readonly Session[],
  activeRunIds: ReadonlySet<string>,
  policy: AgentPolicy,
  maxSteps: number,
  onReconcileState?: (sessionId: string) => Promise<void> | void,
  workspace = "",
  workspaceGeneration = 0,
) {
  const { entries, titles } = useMemo(() => {
    const all = sessionEntries(sessions, activeRunIds);
    return { entries: needsYouEntries(all), titles: new Map(all.map((entry) => [entry.session.id, entry.title])) };
  }, [sessions, activeRunIds]);
  const config = useCallback(
    (session: Session) => buildAgentConfig(undefined, policy, maxSteps, sessionUI(session).delegation),
    [policy, maxSteps],
  );
  const gates = useGateApprovals(entries, config, onReconcileState, workspace, workspaceGeneration);
  return { entries, titles, gates };
}
