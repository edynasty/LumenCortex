import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { joinCommandArgs, splitCommandArgs } from "../../lib/command-line";
import { coreErrorKey } from "../../lib/core-errors";
import type {
  DaemonMCPMutationResult,
  DaemonMCPRecord,
  DaemonMCPScopeView,
  MCPAgentTool,
  MCPConfig,
  MCPConfigScope,
  MCPDefinedScope,
  MCPProtocolMode,
  MCPStatus,
  MCPToolPermission,
} from "../../types";
import { draftStore, sameDraft, useDraft, useSwitchGuard, type PendingSwitch } from "../settings/draft-store";
import {
  daemonConfigForList, daemonMCPBasis, daemonMCPFormPatch, daemonMCPFormProblem, NO_SECRET_EDITS,
  type DaemonMCPForm, type MCPSecretEdits,
} from "./daemon-mcp-form";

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
  daemon?: DaemonMCPForm;
};

/** The MCP pane's controller: scope, layered configs, the form's draft, runtime state and actions. */
export type MCPWorkspaceController = {
  initialRead: "loading" | "failed" | "ready";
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
  daemon: boolean;
  maskedConfig?: DaemonMCPRecord;
  scopedMaskedConfig?: DaemonMCPRecord;
  secretEdits: MCPSecretEdits;
  setSecretEdits: (edits: MCPSecretEdits) => void;
  daemonMutation: DaemonMCPMutationResult | null;
  readConfigs: () => Promise<void>;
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

type DaemonViews = { global: DaemonMCPScopeView; effective: DaemonMCPScopeView; project?: DaemonMCPScopeView };
type ConfigRead = { effective: MCPConfig[]; global: MCPConfig[]; project: MCPConfig[]; daemon?: DaemonViews };

async function readMCPConfigs(workspace: string): Promise<ConfigRead> {
  if (!workspace) {
    const view = await bridge.mcpConfigScopeView("global");
    const global = view ? view.records.map(daemonConfigForList) : await bridge.mcpConfigsScope("global");
    return { effective: global, global, project: [], daemon: view ? { global: view, effective: view } : undefined };
  }
  const effective = await bridge.mcpConfigScopeView("effective");
  if (effective === null) {
    const [effective, global, project] = await Promise.all([
      bridge.mcpConfigsScope("effective"), bridge.mcpConfigsScope("global"), bridge.mcpConfigsScope("project"),
    ]);
    return { effective, global, project };
  }
  const [global, project] = await Promise.all([bridge.mcpConfigScopeView("global"), bridge.mcpConfigScopeView("project")]);
  if (global?.attachmentId !== effective.attachmentId || project?.attachmentId !== effective.attachmentId) {
    throw new Error("The workspace changed while reading MCP configuration");
  }
  return {
    effective: effective.records.map(daemonConfigForList),
    global: global.records.map(daemonConfigForList),
    project: project.records.map(daemonConfigForList),
    daemon: { effective, global, project },
  };
}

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
  const [initialRead, setInitialRead] = useState<MCPWorkspaceController["initialRead"]>("loading");
  const [configs, setConfigs] = useState<MCPConfig[]>([]);
  const [globalConfigs, setGlobalConfigs] = useState<MCPConfig[]>([]);
  const [projectConfigs, setProjectConfigs] = useState<MCPConfig[]>([]);
  // Pick a default once the project layer is known. A manual choice or a restored draft wins on refresh.
  const [chosenScope, setScopeState] = useState<MCPEditScope | undefined>(restored?.scope);
  const scope = workspace ? chosenScope ?? (projectConfigs.length ? "project" : "global") : "global";
  const [statuses, setStatuses] = useState<MCPStatus[]>([]);
  const [tools, setTools] = useState<MCPAgentTool[]>([]);
  const [selectedId, setSelectedId] = useState(restored?.id ?? "");
  const [creating, setCreating] = useState(restored !== undefined && restored.id === "");
  const [busy, setBusy] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [startRefused, setStartRefused] = useState(false);
  const [daemonViews, setDaemonViews] = useState<DaemonViews>();
  const [daemonMutation, setDaemonMutation] = useState<DaemonMCPMutationResult | null>(null);
  // References being replaced are held only by this mounted editor, never by the shared draft store.
  const [secrets, setSecrets] = useState<{ target: string; edits: MCPSecretEdits }>();
  const mutationInFlight = useRef(false);
  const configReadNumber = useRef(0);
  const liveReadNumber = useRef(0);
  const owner = useRef({ workspace, sessionId });
  owner.current = { workspace, sessionId };
  const creatingRef = useRef(creating);
  creatingRef.current = creating;

  // Persisted configuration and live observations are independent: a live refusal must not hide a
  // successfully read configuration, and a late response may not paint a different workspace.
  const readConfigs = useCallback(async () => {
    const read = ++configReadNumber.current;
    const current = () => read === configReadNumber.current && workspace === owner.current.workspace;
    try {
      const next = await readMCPConfigs(workspace);
      if (!current()) return;
      setInitialRead("ready");
      setConfigs(next.effective);
      setGlobalConfigs(next.global);
      setProjectConfigs(next.project);
      setScopeState((current) => current ?? (next.project.length ? "project" : "global"));
      setDaemonViews(next.daemon);
      setSelectedId((id) => {
        if (id === "" && creatingRef.current) return "";
        if (id && next.effective.some((config) => config.id === id)) return id;
        if (id && parseTarget(draftStore.get(workspace, "mcp")?.target)?.id === id) return id;
        return next.effective[0]?.id || "";
      });
    } catch (err) {
      if (current()) {
        setInitialRead((state) => state === "ready" ? state : "failed");
        onError(String(err));
      }
    }
  }, [onError, workspace]);

  const readLive = useCallback(async () => {
    const read = ++liveReadNumber.current;
    if (!workspace) {
      setStatuses([]);
      setTools([]);
      return;
    }
    const current = () => read === liveReadNumber.current && workspace === owner.current.workspace && sessionId === owner.current.sessionId;
    try {
      const [nextStatuses, nextTools] = await Promise.all([bridge.mcpStatuses(sessionId), bridge.mcpTools(sessionId)]);
      if (!current()) return;
      setStatuses(nextStatuses);
      setTools(nextTools);
    } catch (err) {
      if (current()) onError(String(err));
    }
  }, [onError, sessionId, workspace]);

  // Trust changes both the effective record and live tool exposure.
  const refresh = useCallback(async () => {
    await Promise.all([readConfigs(), readLive()]);
  }, [readConfigs, readLive]);

  useEffect(() => {
    setDaemonMutation(null);
  }, [workspace]);
  useEffect(() => {
    void refresh();
  }, [refresh, trusted]);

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
  const daemon = Boolean(daemonViews);
  const findRecord = (view: MCPConfigScope) => daemonViews?.[view]?.records.find((r) => r.serverId === selectedId);
  const scopedMaskedConfig = findRecord(scope);
  const maskedConfig = scopedMaskedConfig ?? findRecord("effective");
  const target = targetOf(scope, selectedId);
  const scopeView = daemonViews?.[scope];
  const baseline = useMemo(() => {
    const value = formOf(selectedConfig);
    return scopeView ? { ...value, daemon: {
      transport: maskedConfig?.transport ?? "stdio" as const,
      url: "",
      includeText: maskedConfig?.include.join("\n") ?? "",
    } } : value;
  }, [selectedConfig, scopeView, maskedConfig]);
  const draft = useDraft({ project: workspace, editor: "mcp", target, baseline, equals: sameDraft, ready: initialRead === "ready" });
  const secretEdits = secrets?.target === `${workspace}:${target}` ? secrets.edits : NO_SECRET_EDITS;
  const secretDirty = Object.values(secretEdits).some((fields) => Object.values(fields).some((value) => value.trim()));
  const discard = () => {
    if (!draft.discard()) return false;
    setSecrets((current) => current === secrets ? undefined : current);
    return true;
  };
  const guard = useSwitchGuard({ dirty: draft.dirty || secretDirty, target: draft.target ?? target, discard });
  const form = draft.value;

  function setForm(updater: (current: MCPForm) => MCPForm) {
    draft.set((current) => {
      const updated = updater(current);
      if (!updated.daemon || !scopeView) return updated;
      const { basis, ...fields } = updated.daemon;
      const withoutBasis = { ...updated, daemon: fields };
      if (sameDraft(withoutBasis, baseline)) return baseline;
      return { ...updated, daemon: { ...fields, basis: basis ?? daemonMCPBasis(scopeView) } };
    });
  }

  function setSecretEdits(edits: MCPSecretEdits) {
    setSecrets({ target: `${workspace}:${target}`, edits });
  }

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

  function beginMutation() {
    if (mutationInFlight.current) return false;
    mutationInFlight.current = true;
    setBusy(true);
    return true;
  }

  function finishMutation() {
    mutationInFlight.current = false;
    setBusy(false);
  }

  async function saveConfig() {
    const id = form.id.trim();
    const command = form.command.trim();
    if (!id || (scopeView ? daemonMCPFormProblem(form, scopedMaskedConfig, secretEdits) : !command) || !beginMutation()) return false;
    // Fields the form does not edit (tool overrides, workspace) are taken from Core's current entry,
    // so an override saved while the form was dirty is not written back over.
    const { scope: _scope, blockedByTrust: _blocked, ...rest } = selectedConfig ?? { id, command };
    try {
      if (scopeView) {
        const outcome = await bridge.applyMCPConfigChange({
          scope, serverId: id, ...(form.daemon?.basis ?? daemonMCPBasis(scopeView)),
          record: daemonMCPFormPatch(form, scopedMaskedConfig, secretEdits),
        });
        if (workspace === owner.current.workspace) setDaemonMutation(outcome);
      } else {
        await bridge.saveMCPConfigScope(scope, {
          ...rest,
          id,
          name: form.name.trim() || undefined,
          command,
          args: splitCommandArgs(form.argsText),
          protocolMode: form.protocolMode,
          disabled: form.disabled,
        });
      }
      await refresh();
      // Clear after Core confirms persistence, even if the independent live read refused.
      if (workspace === owner.current.workspace && discard()) {
        setSelectedId(id);
        setCreating(false);
      }
      return true;
    } catch (err) {
      onError(String(err));
      return false;
    } finally {
      finishMutation();
    }
  }

  async function deleteConfig() {
    if (!selectedId || !beginMutation()) return;
    try {
      if (scopeView) {
        const outcome = await bridge.applyMCPConfigChange({ scope, serverId: selectedId, ...daemonMCPBasis(scopeView) });
        if (workspace === owner.current.workspace) setDaemonMutation(outcome);
      } else {
        await bridge.deleteMCPConfigScope(scope, selectedId);
      }
      if (workspace === owner.current.workspace) {
        setDeleteOpen(false);
        if (discard()) setSelectedId("");
      }
      await refresh();
    } catch (err) {
      onError(String(err));
    } finally {
      finishMutation();
    }
  }

  async function toggleServer() {
    // A blocked project server cannot be started, but one that is still running can be stopped.
    if (!selectedId || (selectedBlocked && !selectedStatus?.running) || !beginMutation()) return;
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
      finishMutation();
    }
  }

  async function refreshTools() {
    if (!selectedId || !selectedStatus?.running || !beginMutation()) return;
    try {
      await bridge.refreshMCPTools(sessionId, selectedId);
      await refresh();
    } catch (err) {
      onError(String(err));
    } finally {
      finishMutation();
    }
  }

  // The override goes through the ordinary config save into LC's own mcp.json of the file the entry
  // came from; Core decides whether it takes effect (a project override needs a trusted workspace).
  // It is an immediate action: the form's draft is not part of it.
  async function setToolPermission(toolName: string, permission: MCPToolPermission | null) {
    if (!selectedId || !selectedScope || !overridesEntry || !beginMutation()) return;
    const entry = overridesEntry;
    const nextTools = { ...(entry.tools || {}) };
    if (permission) nextTools[toolName] = { permission };
    else delete nextTools[toolName];
    const { scope: _scope, blockedByTrust: _blocked, ...rest } = entry;
    try {
      if (daemonViews) {
        const view = daemonViews[selectedScope];
        if (!view) return;
        const outcome = await bridge.applyMCPConfigChange({
          scope: selectedScope, serverId: selectedId, ...daemonMCPBasis(view),
          record: { serverId: selectedId, tools: nextTools },
        });
        if (workspace === owner.current.workspace) setDaemonMutation(outcome);
      } else {
        await bridge.saveMCPConfigScope(selectedScope, {
          ...rest,
          tools: Object.keys(nextTools).length ? nextTools : undefined,
        });
      }
      await refresh();
    } catch (err) {
      onError(String(err));
    } finally {
      finishMutation();
    }
  }

  return {
    initialRead,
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
    setForm,
    dirty: (draft.dirty && draft.target === target) || secretDirty,
    discard,
    daemon,
    maskedConfig,
    scopedMaskedConfig,
    secretEdits,
    setSecretEdits,
    daemonMutation,
    readConfigs,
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
