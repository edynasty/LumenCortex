import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { coreErrorKey } from "../../lib/core-errors";
import { AGENT_LIMITS, builtinAgents } from "../agent-catalog";
import type { AgentCatalog, AgentEntry, AgentImportResult, AgentLimits } from "../../types";

// One shared value: the fallback catalog must keep its identity, or every consumer's memo churns.
const BUILTIN_CATALOG: AgentCatalog = {
  agents: builtinAgents(), limits: AGENT_LIMITS, globalPath: "", globalDigest: "",
};

/**
 * Core's agent catalog for the open workspace: one per window, read by the Agents page and by every
 * composer's agent choice (useAgentSelection), so an agent saved on the page is offered everywhere at
 * once. Loading never blocks the UI: the four built-ins are the initial state, and an unavailable
 * bridge (browser demo, tests) keeps them.
 *
 * The catalog is read again after any global-config write (the page calls reload), when the
 * workspace changes, and after a Save or Delete conflict, so the digest a write carries is the
 * file's current one.
 */
export type AgentCatalogController = {
  /** The merged catalog, built-ins first. */
  agents: AgentEntry[];
  limits: AgentLimits;
  warning?: string;
  /** Why the catalog could not be read; the page shows it instead of the import result. */
  loadError?: string;
  importResult?: AgentImportResult;
  loading: boolean;
  save: (agent: AgentEntry) => Promise<AgentCatalog>;
  remove: (id: string) => Promise<AgentCatalog>;
  /** Closes the one-time agents.json notice; the record keeps what it says about the import. */
  dismissImport: () => Promise<AgentCatalog>;
  /** The compiled-in specialists the page may open a draft from; never catalog entries. */
  presets: () => Promise<AgentEntry[]>;
  reload: () => Promise<AgentCatalog>;
};

export function useAgentCatalog({ workspace }: { workspace: string }): AgentCatalogController {
  const [loaded, setLoaded] = useState<{ workspace: string; catalog: AgentCatalog } | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  // Only the newest read is applied: a slow read of the previous workspace must not land.
  const request = useRef(0);

  const fetchCatalog = useCallback(async (): Promise<AgentCatalog> => {
    const ticket = ++request.current;
    try {
      const next = await bridge.agents();
      if (ticket === request.current) {
        setLoaded({ workspace, catalog: next });
        setLoadError("");
      }
      return next;
    } catch (failure) {
      if (ticket === request.current) setLoadError(failure instanceof Error ? failure.message : String(failure));
      throw failure;
    } finally {
      if (ticket === request.current) setLoading(false);
    }
  }, [workspace]);

  useEffect(() => {
    setLoading(true);
    fetchCatalog().catch(() => undefined);
  }, [fetchCatalog]);

  // A catalog belongs to one workspace: until the new read lands, the built-ins stand in, so the
  // previous project's agents are neither shown nor sent.
  const catalog = loaded && loaded.workspace === workspace ? loaded.catalog : BUILTIN_CATALOG;

  const save = useCallback(async (agent: AgentEntry) => {
    try {
      const next = await bridge.saveAgent(catalog.globalDigest, agent);
      setLoaded({ workspace, catalog: next });
      return next;
    } catch (failure) {
      // The file changed under us. Read it again so the page shows the new content and the next
      // Save carries the current digest, then let the caller show the conflict copy.
      const message = failure instanceof Error ? failure.message : String(failure);
      if (coreErrorKey(message) === "conflict") await fetchCatalog().catch(() => undefined);
      throw failure;
    }
  }, [catalog.globalDigest, fetchCatalog, workspace]);

  const remove = useCallback(async (id: string) => {
    try {
      const next = await bridge.deleteAgent(catalog.globalDigest, id);
      setLoaded({ workspace, catalog: next });
      return next;
    } catch (failure) {
      const message = failure instanceof Error ? failure.message : String(failure);
      if (coreErrorKey(message) === "conflict") await fetchCatalog().catch(() => undefined);
      throw failure;
    }
  }, [catalog.globalDigest, fetchCatalog, workspace]);

  const dismissImport = useCallback(async () => {
    const next = await bridge.dismissAgentImport();
    setLoaded({ workspace, catalog: next });
    return next;
  }, [workspace]);

  const presets = useCallback(async () => bridge.agentPresets(), []);

  const reload = useCallback(async () => {
    setLoading(true);
    return fetchCatalog();
  }, [fetchCatalog]);

  return {
    agents: catalog.agents,
    limits: catalog.limits,
    warning: catalog.warning,
    loadError: loadError || undefined,
    importResult: catalog.import,
    loading,
    save,
    remove,
    dismissImport,
    presets,
    reload,
  };
}
