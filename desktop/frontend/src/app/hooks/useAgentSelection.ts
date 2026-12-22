import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { readComposerPreferences, saveComposerPreferences } from "../composer-preferences";
import { conversationAgents, resolveAgentId, type ComposerAgent } from "../agent-catalog";
import type { AgentEntry } from "../../types";
import type { AgentCatalogController } from "./useAgentCatalog";

type Options = {
  /** The window's catalog (useAgentCatalog). */
  catalog: Pick<AgentCatalogController, "agents" | "loading" | "loadError">;
  /** The open thread, whose pinned agent the composer shows. */
  sessionId: string;
  /** The thread's pinned agent (SessionInfo.Agent); empty before its first turn. */
  pinnedAgent?: string;
  /**
   * The thread is a delegated child. Core keeps its pinned agent and ignores the requested one, so
   * the composer shows the pin, never corrects it and never sends it.
   */
  isChild?: boolean;
  /** Called when the user picks another agent: the next turn must not carry an explicit model. */
  onAgentSelected?: () => void;
};

/** One composer's agent: what its chip shows and what its next turn sends. */
export type AgentSelection = {
  /** The selection: the thread's pinned agent, else the remembered one, else Agent. */
  agentId: string;
  selected?: AgentEntry;
  select: (id: string) => void;
  composerAgent: ComposerAgent;
};

/**
 * A composer's agent choice over the shared catalog. Each composer (the Agents thread, the IDE's
 * Agent panel) has its own, so each sends what it shows. The last pick is remembered by id for the
 * next new conversation; a deleted or delegation-only id falls back to Agent. Opening a thread adopts
 * its pinned agent, and picking another one only changes the selection: the next Start sends the agent
 * alone, so Core re-pins the model to that agent's first model. A child thread shows the agent Core
 * pinned for it.
 */
export function useAgentSelection({ catalog, sessionId, pinnedAgent, isChild, onAgentSelected }: Options): AgentSelection {
  const child = Boolean(isChild);
  const [storedId, setStoredId] = useState(() => readComposerPreferences().agentId);
  // The pick callback is read when a pick happens, so a fresh closure from the caller does not
  // change select's identity (and with it the composer's).
  const onSelected = useRef(onAgentSelected);
  useEffect(() => { onSelected.current = onAgentSelected; }, [onAgentSelected]);

  // A thread's pinned agent is what the composer shows. It is adopted when the thread opens (or
  // when a turn re-pins it), not on every render: a pick made before the turn runs must survive.
  // Leaving the thread resets the key, so reopening it adopts the pin again.
  const synced = useRef("");
  useEffect(() => {
    if (!sessionId) {
      synced.current = "";
      return;
    }
    if (child || !pinnedAgent) return;
    const key = `${sessionId}:${pinnedAgent}`;
    if (synced.current === key) return;
    synced.current = key;
    setStoredId(pinnedAgent);
    saveComposerPreferences({ agentId: pinnedAgent });
  }, [child, pinnedAgent, sessionId]);

  const agentId = child && pinnedAgent ? pinnedAgent : resolveAgentId(catalog.agents, storedId);
  const agents = useMemo(() => {
    const conversation = conversationAgents(catalog.agents);
    if (!child || !pinnedAgent) return conversation;
    // A child's pin may be delegation-only (Explore); the chip still has to name it.
    const pinned = catalog.agents.find((agent) => agent.id === pinnedAgent);
    return pinned && !pinned.forConversation ? [pinned, ...conversation] : conversation;
  }, [catalog.agents, child, pinnedAgent]);
  const selected = useMemo(
    () => catalog.agents.find((agent) => agent.id === agentId),
    [agentId, catalog.agents],
  );

  // A deleted, renamed or delegation-only id is corrected once the catalog has loaded. A failed
  // load corrects nothing: the built-ins standing in must not erase the remembered custom agent.
  const { loading, loadError } = catalog;
  useEffect(() => {
    if (child || loading || loadError || agentId === storedId) return;
    setStoredId(agentId);
    saveComposerPreferences({ agentId });
  }, [agentId, child, loadError, loading, storedId]);

  const select = useCallback((id: string) => {
    const next = resolveAgentId(catalog.agents, id);
    setStoredId(next);
    saveComposerPreferences({ agentId: next });
    // No model is sent with the switch: Core re-pins to the new agent's first model.
    onSelected.current?.();
  }, [catalog.agents]);

  const composerAgent = useMemo(
    () => ({ agents, selectedId: agentId, onSelect: select, locked: child }),
    [agentId, agents, child, select],
  );

  return { agentId, selected, select, composerAgent };
}
