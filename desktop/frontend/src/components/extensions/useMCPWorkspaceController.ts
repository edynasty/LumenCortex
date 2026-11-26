import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { joinCommandArgs, splitCommandArgs } from "../../lib/command-line";
import { coreErrorKey } from "../../lib/core-errors";
import type {
  MCPAgentTool,
  MCPConfig,
  MCPConfigScope,
  MCPDefinedScope,
  MCPProtocolMode,
  MCPStatus,
  MCPToolPermission,
} from "../../types";
import { draftStore, sameDraft, useDraft, useSwitchGuard, type PendingSwitch } from "../settings/draft-store";

type Options = {
  workspace: string;
  sessionId: string;
  /** The open workspace's trust, from the app's one trust source (ConfigState.trusted). */
  trusted: boolean;
  onError: (message: string) => void;
};

/** global | project — the writable config layers (not "effective"). */
export type MCPEditScope = MCPDefinedScope;

/** What the server form edits; everything else (tool overrides, workspace) comes from Core at save. */
export type MCPForm = {
  id: string;
  name: string;
  command: string;
  /** The arguments as typed: split into a list only when saved. */
  argsText: string;
  disabled: boolean;
  protocolMode: MCPProtocolMode;
};

/** The MCP pane's controller: scope, layered configs, the form's draft, runtime state and actions. */
export type MCPWorkspaceController = {
  configs: MCPConfig[];
  projectConfigs: MCPConfig[];
  scope: MCPEditScope;
  tools: MCPAgentTool[];
  selectedId: string;
  /** "Add server" with nothing selected: the form creates a server. */
  creating: boolean;
  /** Changes the scope, the selection or starts a new server; with unsaved edits the save bar asks first. */
  setScope: (next: MCPEditScope) => void;
  select: (id: string) => void;
  beginNew: () => void;
  /** The form: the draft while there is one about the shown server, else the saved entry. */
  form: MCPForm;
  setForm: (updater: (current: MCPForm) => MCPForm) => void;
  dirty: boolean;
  discard: () => void;
  pending: PendingSwitch | null;
  busy: boolean;
  deleteOpen: boolean;
  setDeleteOpen: (open: boolean) => void;
  /** The selected entry as Core lists it in the edited scope, else the effective one. */
  selectedConfig: MCPConfig | undefined;
  selectedScopedConfig: MCPConfig | undefined;
  inherited: boolean;
  statusById: Map<string, MCPStatus>;
  selectedStatus: MCPStatus | undefined;
  selectedTools: MCPAgentTool[];
  /** The permission overrides saved in the file the selected entry comes from. */
  selectedOverrides: NonNullable<MCPConfig["tools"]>;
  /** The file the selected entry is defined in; undefined while nothing is selected. */
  selectedScope: MCPDefinedScope | undefined;
  /** The selected entry belongs to the project file of an untrusted workspace (ADR-0013). */
  selectedBlocked: boolean;
  /** Core refused a start for trust after the pane had rendered (a race); cleared on the next action. */
  startRefused: boolean;
  clearStartRefused: () => void;
  /** Resolves true when Core took the form. */
  saveConfig: () => Promise<boolean>;
  deleteConfig: () => Promise<void>;
  toggleServer: () => Promise<void>;
  refreshTools: () => Promise<void>;
  /** Writes the permission override into the file the selected entry came from; null clears it. */
  setToolPermission: (toolName: string, permission: MCPToolPermission | null) => Promise<void>;
};

const NEW_FORM: MCPForm = { id: "", name: "", command: "", argsText: "", disabled: false, protocolMode: "legacy" };

function formOf(config: MCPConfig | undefined): MCPForm {
  if (!config) return NEW_FORM;
  return {
    id: config.id,
    name: config.name ?? "",
    command: config.command,
    argsText: joinCommandArgs(config.args),
    disabled: Boolean(config.disabled),
    protocolMode: config.protocolMode || "legacy",
  };
}

/** A draft's target: the scope it is saved into and the server ("" for a new one). */
const targetOf = (scope: MCPEditScope, id: string) => `${scope}:${id}`;

function parseTarget(target: string | undefined): { scope: MCPEditScope; id: string } | undefined {
  if (!target) return undefined;
  const at = target.indexOf(":");
  const scope = target.slice(0, at);
  return scope === "global" || scope === "project" ? { scope, id: target.slice(at + 1) } : undefined;
}

/** Where a listed entry is defined: Core's scope, or membership in the project layer. */
function definedScope(config: MCPConfig | undefined, projectConfigs: MCPConfig[]): MCPDefinedScope | undefined {
  if (!config) return undefined;
  if (config.scope) return config.scope;
  return projectConfigs.some((item) => item.id === config.id) ? "project" : "global";
}

export function useMCPWorkspaceController({ workspace, sessionId, trusted, onError }: Options): MCPWorkspaceController {
  // Reopened with unsaved edits: the form opens where they were made.
  const [restored] = useState(() => parseTarget(draftStore.get(workspace, "mcp")?.target));
  const [configs, setConfigs] = useState<MCPConfig[]>([]);
  const [globalConfigs, setGlobalConfigs] = useState<MCPConfig[]>([]);
  const [projectConfigs, setProjectConfigs] = useState<MCPConfig[]>([]);
  const [scope, setScopeState] = useState<Exclude<MCPConfigScope, "effective">>(restored?.scope ?? "project");
  const [statuses, setStatuses] = useState<MCPStatus[]>([]);
  const [tools, setTools] = useState<MCPAgentTool[]>([]);
  const [selectedId, setSelectedId] = useState(restored?.id ?? "");
  const [creating, setCreating] = useState(restored !== undefined && restored.id === "");
  const [busy, setBusy] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [startRefused, setStartRefused] = useState(false);
  const creatingRef = useRef(creating);
  creatingRef.current = creating;

  // Trust is a dependency: listing and tool exposure both change when the user trusts the workspace.
  const refresh = useCallback(async () => {
    if (!workspace) {
      setConfigs([]);
      setGlobalConfigs([]);
      setProjectConfigs([]);
      setStatuses([]);
      setTools([]);
      return;
    }
    try {
      const [nextConfigs, nextGlobal, nextProject, nextStatuses, nextTools] = await Promise.all([
        bridge.mcpConfigsScope("effective"),
        bridge.mcpConfigsScope("global"),
        bridge.mcpConfigsScope("project"),
        bridge.mcpStatuses(sessionId),
        bridge.mcpTools(sessionId),
      ]);
      setConfigs(nextConfigs);
      setGlobalConfigs(nextGlobal);
      setProjectConfigs(nextProject);
      setStatuses(nextStatuses);
      setTools(nextTools);
      setSelectedId((current) => {
        if (current === "" && creatingRef.current) return "";
        if (current && nextConfigs.some((config) => config.id === current)) return current;
        // A server that went away while the form holds unsaved edits for it stays shown: saving recreates it.
        if (current && parseTarget(draftStore.get(workspace, "mcp")?.target)?.id === current) return current;
        return nextConfigs[0]?.id || "";
      });
    } catch (err) {
      onError(String(err));
    }
  }, [onError, sessionId, trusted, workspace]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  // The trust notice is a statement about the current selection and trust state, so a start refusal
  // from an earlier state must not outlive either.
  useEffect(() => {
    setStartRefused(false);
  }, [selectedId, trusted]);

  const scopeConfigs = scope === "global" ? globalConfigs : projectConfigs;
  const selectedEffectiveConfig = configs.find((item) => item.id === selectedId);
  const selectedScopedConfig = scopeConfigs.find((item) => item.id === selectedId);
  const selectedConfig = selectedScopedConfig || selectedEffectiveConfig;
  const inherited = Boolean(selectedId && selectedEffectiveConfig && !selectedScopedConfig);

  // The form is a draft over the saved entry: a refresh (start, stop, tool refresh, an override) gives
  // new config objects but the same values, so unsaved edits stay (M1-L10).
  const baseline = useMemo(() => formOf(selectedConfig), [selectedConfig]);
  const draft = useDraft({ project: workspace, editor: "mcp", target: targetOf(scope, selectedId), baseline, equals: sameDraft });
  const guard = useSwitchGuard(draft);
  const form = draft.value;

  const statusById = useMemo(
    () => new Map(statuses.map((status) => [status.id, status])),
    [statuses],
  );
  const selectedStatus = selectedId ? statusById.get(selectedId) : undefined;
  const selectedTools = useMemo(
    () => tools.filter((tool) => tool.serverId === selectedId),
    [selectedId, tools],
  );
  const selectedScope = definedScope(selectedEffectiveConfig, projectConfigs);
  // Core lists a project-only entry as blocked instead of hiding it, so the reason stays visible.
  const selectedBlocked = Boolean(
    selectedEffectiveConfig?.blockedByTrust || (selectedScope === "project" && !trusted),
  );
  // The entry setToolPermission writes: the one in the file the server is defined in.
  const overridesEntry = (selectedScope === "global" ? globalConfigs : projectConfigs)
    .find((item) => item.id === selectedId) || selectedEffectiveConfig;

  function select(id: string) {
    guard.request(targetOf(scope, id), () => {
      setSelectedId(id);
      setCreating(false);
    });
  }

  function beginNew() {
    guard.request(targetOf(scope, ""), () => {
      setSelectedId("");
      setCreating(true);
    });
  }

  function setScope(next: MCPEditScope) {
    guard.request(targetOf(next, selectedId), () => setScopeState(next));
  }

  async function saveConfig() {
    const id = form.id.trim();
    const command = form.command.trim();
    if (!id || !command || busy) return false;
    // Fields the form does not edit (tool overrides, workspace) are taken from Core's current entry,
    // so an override saved while the form was dirty is not written back over.
    const { scope: _scope, blockedByTrust: _blocked, ...rest } = selectedConfig ?? { id, command };
    setBusy(true);
    try {
      await bridge.saveMCPConfigScope(scope, {
        ...rest,
        id,
        name: form.name.trim() || undefined,
        command,
        args: splitCommandArgs(form.argsText),
        protocolMode: form.protocolMode,
        disabled: form.disabled,
      });
      await refresh();
      // Core may store a normalised form (trimmed name), so the draft is cleared rather than caught up.
      draft.discard();
      setSelectedId(id);
      setCreating(false);
      return true;
    } catch (err) {
      onError(String(err));
      return false;
    } finally {
      setBusy(false);
    }
  }

  async function deleteConfig() {
    if (!selectedId || busy) return;
    setBusy(true);
    try {
      await bridge.deleteMCPConfigScope(scope, selectedId);
      setDeleteOpen(false);
      draft.discard();
      setSelectedId("");
      await refresh();
    } catch (err) {
      onError(String(err));
    } finally {
      setBusy(false);
    }
  }

  async function toggleServer() {
    // A blocked project server cannot be started, but one that is still running can be stopped.
    if (!selectedId || busy || (selectedBlocked && !selectedStatus?.running)) return;
    setBusy(true);
    setStartRefused(false);
    try {
      if (selectedStatus?.running) {
        await bridge.stopMCP(sessionId, selectedId);
      } else {
        await bridge.startMCP(sessionId, selectedId);
      }
      await refresh();
    } catch (err) {
      // Core refuses a project server of an untrusted workspace with ErrUntrustedWorkspace. The pane
      // shows its own trust notice for that refusal instead of a raw error (the trust state can be
      // withdrawn between the render and the click).
      if (coreErrorKey(String(err)) === "untrustedWorkspace") {
        setStartRefused(true);
        await refresh();
      } else {
        onError(String(err));
      }
    } finally {
      setBusy(false);
    }
  }

  async function refreshTools() {
    if (!selectedId || !selectedStatus?.running || busy) return;
    setBusy(true);
    try {
      await bridge.refreshMCPTools(sessionId, selectedId);
      await refresh();
    } catch (err) {
      onError(String(err));
    } finally {
      setBusy(false);
    }
  }

  // The override goes through the ordinary config save into LC's own mcp.json of the file the entry
  // came from; Core decides whether it takes effect (a project override needs a trusted workspace).
  // It is an immediate action: the form's draft is not part of it.
  async function setToolPermission(toolName: string, permission: MCPToolPermission | null) {
    if (!selectedId || !selectedScope || busy) return;
    const entry = overridesEntry;
    if (!entry) return;
    const nextTools = { ...(entry.tools || {}) };
    if (permission) nextTools[toolName] = { permission };
    else delete nextTools[toolName];
    const { scope: _scope, blockedByTrust: _blocked, ...rest } = entry;
    setBusy(true);
    try {
      await bridge.saveMCPConfigScope(selectedScope, {
        ...rest,
        tools: Object.keys(nextTools).length ? nextTools : undefined,
      });
      await refresh();
    } catch (err) {
      onError(String(err));
    } finally {
      setBusy(false);
    }
  }

  return {
    configs,
    projectConfigs,
    scope,
    tools,
    selectedId,
    creating,
    setScope,
    select,
    beginNew,
    form,
    setForm: draft.set,
    dirty: draft.dirty && draft.target === targetOf(scope, selectedId),
    discard: draft.discard,
    pending: guard.pending,
    busy,
    deleteOpen,
    setDeleteOpen,
    selectedConfig,
    selectedScopedConfig,
    inherited,
    statusById,
    selectedStatus,
    selectedTools,
    selectedOverrides: overridesEntry?.tools || {},
    selectedScope,
    selectedBlocked,
    startRefused,
    clearStartRefused: () => setStartRefused(false),
    saveConfig,
    deleteConfig,
    toggleServer,
    refreshTools,
    setToolPermission,
  };
}
