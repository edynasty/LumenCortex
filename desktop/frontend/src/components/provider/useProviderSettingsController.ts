import { useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { coreErrorKey } from "../../lib/core-errors";
import type {
  AgentEntry,
  ConfigState,
  ProviderCatalog,
  ProviderCatalogDocument,
  ProviderCatalogScope,
  ProviderModel,
  ProviderPackage,
  ReasoningEffortChoices,
} from "../../types";
import { draftStore, sameDraft, useDraft, useDraftEditors, type PendingSwitch } from "../settings/draft-store";
import { providerCopy, type ProviderLocale } from "./provider-copy";
import { cacheChoices, candidates, catalogText, parseCatalog, renameRoleModels, tierChoices, withRole } from "./catalog-draft";
import { useProviderRuntimeActions, type ProviderNotice } from "./useProviderRuntimeActions";
import { providerPresets, type ProviderPreset } from "./provider-presets";
import {
  cloneCatalog,
  displayPackage,
  emptyModel,
  emptyProvider,
  envNameValid,
  envReference,
  modelFromDraft,
  modelToDraft,
  providerToDraft,
  type DeleteTarget,
  type ModelDraft,
  type ProviderDraft,
} from "./provider-settings-model";

const NO_EFFORTS: ReasoningEffortChoices = { levels: [], accepted: {} };
const EMPTY_CATALOG: ProviderCatalog = { providers: {} };

/** ModelInfo has no wire protocol on the bridge. Retain only protocol and role hints for
 * the agent form; the daemon's FirstModel is authoritative for a saved route. */
export function useAgentTierRouting(workspace: string, trusted: boolean, agents: AgentEntry[], onError: (message: string) => void) {
  const [routing, setRouting] = useState<{
    packages: Map<string, ProviderPackage>;
    roleProviders: Map<string, string>;
  }>();
  useEffect(() => {
    let cancelled = false;
    setRouting(undefined);
    async function load() {
      const [global, project] = await Promise.all([
        bridge.providerCatalogScope("global"),
        workspace && trusted ? bridge.providerCatalogScope("workspace") : undefined,
      ]);
      if (cancelled) return;
      const packages = new Map<string, ProviderPackage>();
      const roleProviders = new Map<string, string>();
      for (const doc of [global, project]) {
        if (!doc) continue;
        for (const [id, provider] of Object.entries(doc.catalog.providers)) {
          if (provider.package) packages.set(id, displayPackage(provider.package));
        }
        for (const [role, chain] of Object.entries(doc.catalog.roles ?? {})) {
          const first = Array.isArray(chain) ? chain[0] : chain;
          if (first) roleProviders.set(`@${role}`, first.split("/", 1)[0]);
        }
      }
      setRouting({ packages, roleProviders });
    }
    load().catch((error) => { if (!cancelled) onError(String(error)); });
    return () => { cancelled = true; };
    // A fresh catalog may reflect a project-only change without a new global digest.
  }, [workspace, trusted, agents, onError]);
  return routing;
}

const scopeStorageKey = (workspace: string) => `lcx-provider-scope:${workspace || "__global__"}`;

function initialScope(workspace: string): ProviderCatalogScope {
  if (!workspace) return "global";
  return localStorage.getItem(scopeStorageKey(workspace)) === "workspace" ? "workspace" : "global";
}

/** The draft stays bound to both the format/path and content identity it was based on. */
export type AdvancedDraft = { text: string; digest: string; path: string; catalog: ProviderCatalog };
const sameAdvanced = (a: AdvancedDraft, b: AdvancedDraft) => a.text === b.text;

/** The pane's three draft editors; a question about dropping one is asked in its own bar. */
export type ProviderFormEditor = "provider" | "model" | "advanced";

/** "new" while a provider is being added, else the id of the one edited. */
export type ProviderEditing = string | "new" | null;
export type ModelEditing = { providerId: string; modelId?: string } | null;

// Draft targets are JSON arrays, so no character in an id can make two targets equal.
const providerTarget = (scope: ProviderCatalogScope, editing: ProviderEditing) => JSON.stringify([scope, editing]);
const modelTarget = (scope: ProviderCatalogScope, editing: ModelEditing) =>
  JSON.stringify([scope, editing?.providerId ?? null, editing?.modelId ?? null]);

const isScope = (value: unknown): value is ProviderCatalogScope => value === "global" || value === "workspace";

function parseTarget(target: string | undefined): unknown[] | undefined {
  if (target === undefined) return undefined;
  try {
    const parsed: unknown = JSON.parse(target);
    return Array.isArray(parsed) ? parsed : undefined;
  } catch {
    return undefined;
  }
}

/** The forms a remounted pane reopens: those whose unsaved edits are in the drafts. */
function restoredForms(workspace: string) {
  const provider = parseTarget(draftStore.get(workspace, "provider")?.target);
  const model = parseTarget(draftStore.get(workspace, "model")?.target);
  const advanced = draftStore.get(workspace, "advanced")?.target;
  const editingProvider: ProviderEditing = provider && typeof provider[1] === "string" ? provider[1] : null;
  const editingModel: ModelEditing = model && typeof model[1] === "string"
    ? { providerId: model[1], modelId: typeof model[2] === "string" ? model[2] : undefined }
    : null;
  return {
    scope: [provider?.[0], model?.[0], advanced].find(isScope),
    editingProvider,
    editingModel,
    advanced: isScope(advanced),
  };
}

function presetDraft(preset: ProviderPreset): ProviderDraft {
  return {
    id: preset.id,
    name: preset.name,
    package: preset.package,
    baseURL: preset.baseURL,
    endpoint: "",
    apiKey: preset.envVar,
    secretRef: "",
  };
}

type Options = {
  locale: ProviderLocale;
  workspace: string;
  config: ConfigState;
  onConfigChanged: () => void;
  onError: (message: string) => void;
};

type CatalogFiles = { global: ProviderCatalogDocument; workspace?: ProviderCatalogDocument };
type CatalogSource = {
  files?: CatalogFiles;
  modelsByRef: ReadonlyMap<string, ConfigState["models"][number]>;
  tiersCurrent: boolean;
  failed: boolean;
  retry: () => void;
  saving: boolean;
  save: (kind: ProviderCatalogScope, next: ProviderCatalog, onFailure?: (message: string) => void, digest?: string) => Promise<boolean>;
  reload: (kind: ProviderCatalogScope) => Promise<void>;
};

// Never write the merged view. Each edit targets one raw document, carrying its own path and digest.
function useCatalogFiles({ workspace, config, onConfigChanged, onError }: Options, scope: ProviderCatalogScope | "default"): CatalogSource {
  const project = Boolean(workspace && (scope === "workspace" || config.trusted));
  const enabled = scope !== "default" || Boolean(config.model && config.models?.length);
  const [attempt, setAttempt] = useState(0);
  const [failedRead, setFailedRead] = useState("");
  const identity = JSON.stringify([workspace, project, scope, attempt, enabled]);
  // A project-only change can move Fast's target even if the global file is byte-identical.
  const version = JSON.stringify([config.globalDigest, project ? config.workspaceDigest : null]);
  const [loaded, setLoaded] = useState<{ identity: string; version: string; files: CatalogFiles; beforeRefresh?: ConfigState["models"] }>();
  const [saving, setSaving] = useState(false);
  const writing = useRef(false);
  const files = loaded?.identity === identity && (loaded.version === version ||
    (loaded.files.global.digest === config.globalDigest && (!project || loaded.files.workspace?.digest === (config.workspaceDigest ?? ""))))
    ? loaded.files : undefined;
  // Core knows the effective tiers after trust and inheritance. A receipt or conflict reload
  // supersedes the old picker snapshot until onConfigChanged delivers a fresh one.
  const modelsByRef = useMemo(() => new Map((config.models ?? []).map((row) => [row.ref, row])), [config.models]);
  const tiersCurrent = files?.global.digest === config.globalDigest && loaded?.beforeRefresh !== config.models;
  useEffect(() => {
    // A different pane (or the CLI) may have changed the catalog. Our own save receipt
    // already carries the new digest; avoid unmounting the focused control just to reread it.
    if (!enabled || files) return;
    let cancelled = false;
    setLoaded(undefined);
    setFailedRead("");
    async function load() {
      const [global, local] = await Promise.all([
        bridge.providerCatalogScope("global"), project ? bridge.providerCatalogScope("workspace") : undefined,
      ]);
      if (!cancelled) setLoaded({ identity, version, files: { global, workspace: local } });
    }
    load().catch((err) => {
      if (cancelled) return;
      setFailedRead(identity);
      onError(String(err));
    });
    return () => { cancelled = true; };
  }, [enabled, identity, project, version, onError]);

  function adopt(kind: ProviderCatalogScope, file: ProviderCatalogDocument) {
    setLoaded((current) => current?.identity === identity
      ? { identity, version, files: { ...current.files, [kind]: file }, beforeRefresh: config.models } : current);
    onConfigChanged();
  }
  async function reload(kind: ProviderCatalogScope) {
    try {
      adopt(kind, await bridge.providerCatalogScope(kind));
    } catch (err) {
      onError(String(err));
    }
  }
  async function save(kind: ProviderCatalogScope, next: ProviderCatalog, onFailure = onError, digest?: string) {
    const file = files?.[kind];
    if (!file || writing.current) return false;
    writing.current = true;
    setSaving(true);
    try {
      adopt(kind, await bridge.saveProviderCatalogScope(kind, { ...file, digest: digest ?? file.digest, catalog: next }));
      return true;
    } catch (err) {
      const message = String(err);
      if (coreErrorKey(message) === "conflict") await reload(kind);
      onFailure(message);
      return false;
    } finally {
      writing.current = false;
      setSaving(false);
    }
  }
  return { files, modelsByRef, tiersCurrent, saving, save, reload, failed: failedRead === identity, retry: () => setAttempt((value) => value + 1) };
}

export type ModelFastState = {
  ref: string;
  scope: ProviderCatalogScope;
  tier: string;
  blocked?: string;
  saving: boolean;
  toggle: () => Promise<void>;
};

// Use the exact catalog key, not a display name or upstream model ID. A model override wins
// over the provider default, including the explicit "none" required to turn inherited Fast off.
function modelFastState(options: Options, source: CatalogSource, scope: ProviderCatalogScope,
  providerId: string, modelId: string, dirty: boolean): ModelFastState | undefined {
  const { files, saving, save } = source;
  const catalog = files?.[scope]?.catalog;
  const provider = catalog?.providers[providerId];
  const model = provider?.models?.[modelId];
  if (!files || !catalog || !provider || !model) return;
  const t = providerCopy[options.locale];
  const global = files.global.catalog.providers[providerId];
  const project = options.config.trusted ? files.workspace?.catalog.providers[providerId] : undefined;
  const override = project?.models?.[modelId]?.serviceTier;
  const pkg = project?.package || global?.package;
  const ref = `${providerId}/${modelId}`;
  const effective = source.modelsByRef.get(ref);
  // The picker has no project digest. A just-saved project override must win even when
  // the user changes panes before the picker refresh completes.
  const tier = override || global?.models?.[modelId]?.serviceTier || project?.settings?.serviceTier ||
    (source.tiersCurrent && effective?.serviceTier) || global?.settings?.serviceTier || "";
  // A protocol can encode priority without this model being allowed to use it.
  // Keep a way to switch off an existing override, never offer to switch it on speculatively.
  if (!effective?.supportsFast && tier !== "priority") return;
  const blocked = scope === "workspace" && !options.config.trusted ? t.fastTrust
    : scope === "global" && override ? t.fastProjectOverride
    : !tierChoices(pkg).includes("priority") ? t.fastUnsupported
    : dirty ? t.fastDraft : undefined;
  return {
    ref, scope, tier, blocked, saving,
    async toggle() {
      if (blocked || saving) return;
      const updated = { ...model, serviceTier: tier === "priority" ? "none" : "priority" };
      const entry = { ...provider, models: { ...provider.models, [modelId]: updated } };
      await save(scope, { ...catalog, providers: { ...catalog.providers, [providerId]: entry } });
    },
  };
}

export function useDefaultModelFast(options: Options) {
  const source = useCatalogFiles(options, "default");
  const editors = useDraftEditors(options.workspace);
  const { files } = source;
  const { model, models } = options.config;
  if (!files || !model) return;
  // Core normally supplies a concrete ref. A role selector refers to its primary candidate,
  // never to a same-named model on another provider or the next failover candidate.
  let ref = model;
  if (model.startsWith("@") && !model.includes("/")) {
    const role = model.slice(1);
    const project = files.workspace?.catalog;
    const global = files.global.catalog;
    const chain = project?.roles?.[role] ?? global.roles?.[role] ?? project?.roles?.default ?? global.roles?.default;
    const first = Array.isArray(chain) ? chain[0] : chain;
    if (!first) return;
    ref = models.some((row) => row.ref === first) ? first : candidates(first, global)[0].model;
  }
  if (!models.some((row) => row.ref === ref)) return;
  const [providerId, modelId] = ref.split("/");
  const scope = files.workspace?.catalog.providers[providerId]?.models?.[modelId] ? "workspace" : "global";
  const dirty = editors.some((editor) => {
    if (editor !== "advanced" && editor !== "model" && editor !== "provider") return false;
    const target = draftStore.get(options.workspace, editor)?.target;
    return (editor === "advanced" ? target : parseTarget(target)?.[0]) === scope;
  });
  return modelFastState(options, source, scope, providerId, modelId, dirty);
}

/**
 * The provider panes' shared controller: scope, catalog, the three drafts (provider form, model form,
 * advanced catalog) and runtime actions. A draft lives in the draft store (docs/desktop-2.0/module-1-shell/
 * DESIGN.md §7.3), so a remounted pane reopens the form it belongs to; a switch that would drop one asks
 * first in that form's save bar.
 */
export type ProviderSettingsController = {
  scope: ProviderCatalogScope;
  setScope: (next: ProviderCatalogScope) => void;
  catalog: ProviderCatalog;
  loading: boolean;
  loadFailed: boolean;
  retry: () => void;
  saving: boolean;
  providers: [string, ProviderCatalog["providers"][string]][];
  packageFor: (providerId: string) => ProviderPackage;
  /** The provider last picked or edited. */
  selectedProvider: string | null;
  selectProvider: (providerId: string) => void;
  editingProvider: ProviderEditing;
  providerDraft: ProviderDraft;
  setProviderDraft: (draft: ProviderDraft) => void;
  providerDirty: boolean;
  /** Why the provider form cannot be saved. */
  providerProblem: string | undefined;
  closeProvider: () => void;
  editingModel: ModelEditing;
  modelDraft: ModelDraft;
  setModelDraft: (draft: ModelDraft) => void;
  modelDirty: boolean;
  modelProblem: string | undefined;
  closeModel: () => void;
  // Core's reasoning.format values for the package being edited, and Core's effort levels with
  // the ones each format accepts. Both come from the backend so the form never carries its own
  // copy of the vocabulary or of the rules.
  reasoningFormats: string[];
  reasoningEfforts: ReasoningEffortChoices;
  // The refusal of the last model save, shown in the form it came from.
  modelError: string;
  advancedOpen: boolean;
  setAdvancedOpen: (value: boolean | ((current: boolean) => boolean)) => void;
  path: string;
  yaml: boolean;
  advancedCatalog?: ProviderCatalog;
  advancedText: string;
  setAdvancedText: (text: string) => void;
  advancedDirty: boolean;
  /** The file changed after the advanced edit began: saving it would overwrite that change. */
  advancedStale: boolean;
  discardAdvanced: () => void;
  deleteTarget: DeleteTarget | null;
  setDeleteTarget: (value: DeleteTarget | null) => void;
  providerAction: string | null;
  providerNotice: Record<string, ProviderNotice | undefined>;
  /** A switch waiting for the user, and the form whose bar asks. */
  pending: PendingSwitch | null;
  pendingIn: ProviderFormEditor | null;
  /** The form the user last opened (Edit, Add), and a count that grows with every opening. */
  reveal: { form: ProviderFormEditor; seq: number } | null;
  /** Opens the form of a new provider: with its unsaved edits, or filled from a preset, or blank (null). */
  startAddProvider: (preset?: ProviderPreset | null) => void;
  startEditProvider: (providerId: string) => void;
  commitProvider: () => Promise<boolean>;
  removeProvider: (providerId: string) => Promise<void>;
  startAddModel: (providerId: string) => void;
  startEditModel: (providerId: string, modelId: string) => void;
  commitModel: () => Promise<boolean>;
  removeModel: (providerId: string, modelId: string) => Promise<void>;
  setDefaultModel: (providerId: string, modelId: string) => Promise<void>;
  modelFast: (providerId: string, modelId: string) => ModelFastState | undefined;
  testConnection: (providerId: string, draftApiKey?: string) => Promise<void>;
  discoverModels: (providerId: string) => Promise<void>;
  reloadCatalog: () => Promise<void>;
  saveAdvanced: () => Promise<boolean>;
};

export function useProviderSettingsController(options: Options): ProviderSettingsController {
  const { locale, workspace, onError } = options;
  const t = providerCopy[locale];
  const [restored] = useState(() => restoredForms(workspace));
  const [scope, setScopeState] = useState<ProviderCatalogScope>(() => restored.scope ?? initialScope(workspace));
  const source = useCatalogFiles(options, scope);
  const { files, saving } = source;
  const loaded = files?.[scope];
  const [selectedProvider, setSelectedProvider] = useState<string | null>(
    () => restored.editingModel?.providerId ?? (restored.editingProvider !== "new" ? restored.editingProvider : null),
  );
  const [editingProvider, setEditingProvider] = useState<ProviderEditing>(restored.editingProvider);
  const [editingModel, setEditingModel] = useState<ModelEditing>(restored.editingModel);
  const [modelError, setModelError] = useState("");
  // Bumped by the user's openings only: a form shown again on a remount (its draft restored) is left
  // where it is, while one opened by a click is brought into view (ProviderForms useReveal).
  const [reveal, setReveal] = useState<ProviderSettingsController["reveal"]>(null);
  const opened = (form: ProviderFormEditor) => setReveal((current) => ({ form, seq: (current?.seq ?? 0) + 1 }));
  const [reasoningFormats, setReasoningFormats] = useState<string[]>([]);
  const [reasoningEfforts, setReasoningEfforts] = useState<ReasoningEffortChoices>(NO_EFFORTS);
  const [advancedOpen, setAdvancedOpen] = useState(restored.advanced);
  const [deletion, setDeletion] = useState<{ target: DeleteTarget; revision: string } | null>(null);

  const catalog = loaded?.catalog ?? EMPTY_CATALOG;
  const providers = useMemo(
    () => Object.entries(catalog.providers || {}).sort(([a], [b]) => a.localeCompare(b)),
    [catalog],
  );
  // The editor works on the raw file. Resolve only the protocol for project overrides;
  // never copy global settings, credentials or models into the project draft.
  const globalPackages = useMemo(() => {
    if (scope !== "workspace" || !files) return;
    const packages = new Map<string, ProviderPackage>();
    for (const [id, entry] of Object.entries(files.global.catalog.providers)) {
      if (entry.package) packages.set(id, entry.package);
    }
    return packages;
  }, [scope, files?.global]);
  const packageFor = (id: string) => displayPackage(catalog.providers[id]?.package || globalPackages?.get(id));
  const ready = Boolean(loaded);

  const providerBaseline = useMemo(() => {
    const entry = editingProvider && editingProvider !== "new" ? catalog.providers[editingProvider] : undefined;
    return entry && editingProvider ? providerToDraft(editingProvider, entry, globalPackages?.get(editingProvider)) : emptyProvider;
  }, [catalog, editingProvider, globalPackages]);
  const revision = JSON.stringify([loaded?.path, loaded?.digest]);
  const shownProvider = providerTarget(scope, editingProvider);
  // While a write is in flight even an edit back to the old baseline is a new draft.
  const formReady = ready && !saving;
  const provider = useDraft({
    project: workspace, editor: "provider", target: shownProvider, baseline: providerBaseline, equals: sameDraft, ready: formReady, revision,
  });

  // A draft can outlive the global protocol it was displayed with. Keep
  // following that protocol until the user actually edits this field.
  const inherited = scope === "workspace" && editingProvider && editingProvider !== "new" && !catalog.providers[editingProvider]?.package;
  const providerDraft = inherited && !provider.value.packageEdited && provider.value.package !== providerBaseline.package
    ? { ...provider.value, package: providerBaseline.package } : provider.value;
  function setProviderDraft(next: ProviderDraft) {
    if (inherited && next.package !== providerDraft.package) {
      if (next.package !== providerBaseline.package) next.packageEdited = true;
      else delete next.packageEdited;
    }
    provider.set(next);
  }

  const modelBaseline = useMemo(() => {
    const modelId = editingModel?.modelId;
    const entry = modelId ? catalog.providers[editingModel.providerId]?.models?.[modelId] : undefined;
    return entry && modelId ? modelToDraft(modelId, entry) : emptyModel;
  }, [catalog, editingModel]);
  const shownModel = modelTarget(scope, editingModel);
  const model = useDraft({
    project: workspace, editor: "model", target: shownModel, baseline: modelBaseline, equals: sameDraft, ready: formReady, revision,
  });

  const path = loaded?.path ?? "";
  const yaml = /\.ya?ml$/i.test(path);
  const advancedBaseline = useMemo<AdvancedDraft>(
    () => ({ text: catalogText(catalog, yaml), digest: loaded?.digest ?? "", path, catalog }),
    [catalog, loaded, yaml, path],
  );
  const advanced = useDraft({
    project: workspace, editor: "advanced", target: scope, baseline: advancedBaseline, equals: sameAdvanced, ready,
  });
  // Invalid text may contain a pasted key. It lives only with this input, never in the shared
  // draft store, errors or a bridge request. A corrected draft retains its original CAS target.
  const [invalid, setInvalid] = useState<Omit<AdvancedDraft, "catalog"> | null>(null);
  const advancedCatalog = invalid ? undefined : advanced.value.catalog;
  const draftVersion = invalid ?? advanced.value;
  const advancedDirty = advanced.dirty || invalid !== null;
  const advancedStale = advancedDirty && Boolean(loaded) &&
    (draftVersion.digest !== loaded?.digest || draftVersion.path !== path);
  function setAdvancedText(text: string) {
    const parsed = parseCatalog(text, yaml, globalPackages);
    const edit = { text, digest: draftVersion.digest, path: draftVersion.path };
    if (!parsed) {
      setInvalid(edit);
      return;
    }
    setInvalid(null);
    advanced.set({ ...edit, catalog: parsed });
  }

  // A switch that would drop a form's unsaved edits waits for the user, asked in that form's bar.
  const [queued, setQueued] = useState<{ drop: ProviderFormEditor[]; run: () => void } | null>(null);
  const drafts = { provider, model, advanced: { dirty: advancedDirty, target: scope } };
  function guard(drop: { editor: ProviderFormEditor; keep?: string }[], run: () => void) {
    const lost = drop
      .filter(({ editor, keep }) => drafts[editor].dirty && drafts[editor].target !== keep)
      .map(({ editor }) => editor);
    if (!lost.length) {
      run();
      return;
    }
    // The advanced section may be folded; the question has to be seen.
    if (lost[0] === "advanced") setAdvancedOpen(true);
    setQueued({ drop: lost, run });
  }
  const pending: PendingSwitch | null = queued && {
    onConfirm: () => {
      for (const editor of queued.drop) draftStore.clear(workspace, editor);
      if (queued.drop.includes("advanced")) setInvalid(null);
      setQueued(null);
      queued.run();
    },
    onCancel: () => setQueued(null),
  };

  function setScope(next: ProviderCatalogScope) {
    const safeScope = !workspace && next === "workspace" ? "global" : next;
    if (safeScope === scope) return;
    guard([{ editor: "provider" }, { editor: "model" }, { editor: "advanced" }], () => {
      setEditingProvider(null);
      setEditingModel(null);
      setSelectedProvider(null);
      setScopeState(safeScope);
      if (workspace) localStorage.setItem(scopeStorageKey(workspace), safeScope);
    });
  }

  // The format choices, and the levels each format accepts, follow the package of the provider
  // whose model is open.
  const editingPackage = ready && editingModel ? packageFor(editingModel.providerId) : "";
  useEffect(() => {
    setReasoningFormats([]);
    setReasoningEfforts(NO_EFFORTS);
    if (!editingPackage) return;
    let cancelled = false;
    Promise.all([bridge.reasoningFormats(editingPackage), bridge.reasoningEfforts(editingPackage)])
      .then(([formats, efforts]) => {
        if (cancelled) return;
        setReasoningFormats(formats);
        setReasoningEfforts(efforts);
      })
      .catch((err) => {
        if (!cancelled) onError(String(err));
      });
    return () => {
      cancelled = true;
    };
  }, [editingPackage, onError]);

  function saveCatalog(next: ProviderCatalog, onFailure?: (message: string) => void, digest?: string) {
    return source.save(scope, next, onFailure, digest);
  }

  function selectProvider(providerId: string) {
    guard([
      { editor: "provider", keep: providerTarget(scope, providerId) },
      { editor: "model", keep: editingModel?.providerId === providerId ? shownModel : undefined },
    ], () => {
      setSelectedProvider(providerId);
      if (editingProvider !== providerId) setEditingProvider(null);
      if (editingModel?.providerId !== providerId) setEditingModel(null);
    });
  }

  // "Add provider" reopens a new provider's unsaved form. A preset or a blank form replaces it, so that
  // asks first, unless all it holds is a preset nobody has touched.
  function startAddProvider(preset?: ProviderPreset | null) {
    const target = providerTarget(scope, "new");
    const untouched = providerPresets.some((each) => sameDraft(presetDraft(each), provider.value));
    guard([{ editor: "provider", keep: preset === undefined || untouched ? target : undefined }, { editor: "model" }], () => {
      setEditingProvider("new");
      setEditingModel(null);
      opened("provider");
      if (preset) draftStore.set(workspace, "provider", { target, value: presetDraft(preset), revision });
      else if (preset === null) draftStore.clear(workspace, "provider");
    });
  }

  function startEditProvider(providerId: string) {
    guard([{ editor: "provider", keep: providerTarget(scope, providerId) }, { editor: "model" }], () => {
      setEditingProvider(providerId);
      setSelectedProvider(providerId);
      setEditingModel(null);
      opened("provider");
    });
  }

  function providerProblemOf(draft: ProviderDraft): string | undefined {
    if (provider.stale) return t.advancedStale;
    const id = draft.id.trim();
    if (!id || id.includes("/")) return t.invalidProviderId;
    // A literal key pasted into the env-name field is refused here (Core's schema would
    // reject it on save anyway); only the variable-name shape may travel into the file.
    if (!envNameValid(draft.apiKey)) return t.invalidEnvName;
    if (!cacheChoices(draft.package).includes(draft.promptCache ?? "")) return t.cacheUnsupported;
    const previousId = editingProvider && editingProvider !== "new" ? editingProvider : null;
    if (catalog.providers[id] && previousId !== id) return t.providerIdConflict;
    return undefined;
  }

  async function commitProvider(): Promise<boolean> {
    const draft = providerDraft;
    const problem = providerProblemOf(draft);
    if (problem) {
      onError(problem);
      return false;
    }
    const id = draft.id.trim();
    const previousId = editingProvider && editingProvider !== "new" ? editingProvider : null;
    const next = cloneCatalog(catalog);
    const previous = previousId ? next.providers[previousId] : undefined;

    if (previousId && previousId !== id) {
      renameRoleModels(next, (ref) => ref.startsWith(`${previousId}/`) ? id + ref.slice(previousId.length) : ref);
      delete next.providers[previousId];
      if (next.model?.startsWith(previousId + "/")) {
        next.model = id + next.model.slice(previousId.length);
      }
    }

    next.providers[id] = {
      name: draft.name.trim() || id,
      // Keep following the global package unless the protocol or provider id changed.
      package: inherited && previousId === id && !draft.packageEdited
        ? undefined : draft.package,
      settings: {
        baseURL: draft.baseURL.trim() || undefined,
        endpoint: draft.endpoint.trim() || undefined,
        serviceTier: draft.serviceTier || undefined,
        promptCache: draft.promptCache || undefined,
        // An env name wins; otherwise a loaded {secret:NAME} reference is kept as-is.
        apiKey: envReference(draft.apiKey) ?? (draft.secretRef || undefined),
      },
      models: previous?.models || {},
      // The backend keeps the fields the panel does not edit (headers, timeouts, ...) only if it
      // knows which entry they belong to.
      renamedFrom: previousId && previousId !== id ? previousId : undefined,
    };

    if (!(await saveCatalog(next))) return false;
    if (provider.discard()) {
      setEditingProvider(null);
      setSelectedProvider(id);
    }
    return true;
  }

  function closeProvider() {
    provider.discard();
    setEditingProvider(null);
  }

  async function removeProvider(providerId: string) {
    const next = cloneCatalog(catalog);
    delete next.providers[providerId];
    if (next.model?.startsWith(providerId + "/")) {
      next.model = undefined;
    }
    if (!(await saveCatalog(next))) return;
    if (selectedProvider === providerId) setSelectedProvider(null);
    if (editingProvider === providerId) closeProvider();
    if (editingModel?.providerId === providerId) closeModel();
  }

  function startAddModel(providerId: string) {
    guard([{ editor: "provider" }, { editor: "model", keep: modelTarget(scope, { providerId }) }], () => {
      setSelectedProvider(providerId);
      setEditingModel({ providerId });
      setModelError("");
      opened("model");
    });
  }

  function startEditModel(providerId: string, modelId: string) {
    guard([{ editor: "provider" }, { editor: "model", keep: modelTarget(scope, { providerId, modelId }) }], () => {
      setSelectedProvider(providerId);
      setEditingModel({ providerId, modelId });
      setModelError("");
      opened("model");
    });
  }

  function modelProblemOf(draft: ModelDraft): string | undefined {
    if (model.stale) return t.advancedStale;
    if (!editingModel) return undefined;
    const modelId = draft.id.trim();
    if (!modelId || modelId.includes("/")) return t.invalidModelId;
    if (!cacheChoices(packageFor(editingModel.providerId)).includes(draft.promptCache ?? "")) return t.cacheUnsupported;
    const currentProvider = catalog.providers[editingModel.providerId];
    if (currentProvider?.models?.[modelId] && editingModel.modelId !== modelId) return t.modelIdConflict;
    return undefined;
  }

  async function commitModel(): Promise<boolean> {
    if (!editingModel) return false;
    const draft = model.value;
    const problem = modelProblemOf(draft);
    if (problem) {
      onError(problem);
      return false;
    }
    const modelId = draft.id.trim();
    setModelError("");
    const next = cloneCatalog(catalog);
    const target = next.providers[editingModel.providerId];
    if (!target) return false;
    target.models ||= {};

    const oldModelId = editingModel.modelId;
    if (oldModelId && oldModelId !== modelId) {
      const prefix = `${editingModel.providerId}/`;
      renameRoleModels(next, (ref) => ref === prefix + oldModelId ? prefix + modelId : ref);
      delete target.models[oldModelId];
      if (next.model === editingModel.providerId + "/" + oldModelId) {
        next.model = editingModel.providerId + "/" + modelId;
      }
    }

    target.models[modelId] = {
      ...modelFromDraft(draft),
      renamedFrom: oldModelId && oldModelId !== modelId ? oldModelId : undefined,
    } satisfies ProviderModel;
    if (!(await saveCatalog(next, setModelError))) return false;
    if (model.discard()) setEditingModel(null);
    return true;
  }

  function closeModel() {
    model.discard();
    setEditingModel(null);
    setModelError("");
  }

  async function removeModel(providerId: string, modelId: string) {
    const next = cloneCatalog(catalog);
    const target = next.providers[providerId];
    if (!target?.models) return;
    delete target.models[modelId];
    if (next.model === providerId + "/" + modelId) {
      next.model = undefined;
    }
    if (!(await saveCatalog(next))) return;
    if (editingModel?.providerId === providerId && editingModel.modelId === modelId) closeModel();
  }

  async function setDefaultModel(providerId: string, modelId: string) {
    const next = cloneCatalog(catalog);
    const ref = providerId + "/" + modelId;
    if (!yaml && next.model && !next.roles?.default) {
      next.model = ref;
      await saveCatalog(next);
      return;
    }
    const chain = candidates(next.roles?.default, next);
    const selected = chain.find((item) => item.model === ref);
    const remaining = selected ? chain.filter((item) => item.model !== ref) : chain.slice(1);
    await saveCatalog(withRole(next, "default", [selected ?? { model: ref }, ...remaining]));
  }

  const {
    providerAction,
    providerNotice,
    testConnection,
    discoverModels,
  } = useProviderRuntimeActions({
    scope,
    catalog,
    locale,
    onError,
    onSaveCatalog: saveCatalog,
    onExpandedProvider: setSelectedProvider,
  });

  // The edit is saved against the version it began from: Core refuses it as a conflict when the file
  // changed since, instead of the whole-file replacement dropping that change.
  async function saveAdvanced(): Promise<boolean> {
    if (!advancedCatalog || advancedStale) return false;
    if (!(await saveCatalog(advancedCatalog, undefined, advanced.value.digest))) return false;
    advanced.discard();
    return true;
  }

  const providerDirty = provider.dirty && provider.target === shownProvider;
  const modelDirty = model.dirty && model.target === shownModel;
  return {
    scope,
    setScope,
    catalog,
    loading: !ready,
    loadFailed: source.failed,
    retry: source.retry,
    saving,
    providers,
    packageFor,
    selectedProvider,
    selectProvider,
    editingProvider,
    providerDraft,
    setProviderDraft,
    providerDirty,
    providerProblem: providerDirty ? providerProblemOf(providerDraft) : undefined,
    closeProvider,
    editingModel,
    modelDraft: model.value,
    setModelDraft: model.set,
    modelDirty,
    modelProblem: modelDirty ? modelProblemOf(model.value) : undefined,
    closeModel,
    reasoningFormats,
    reasoningEfforts,
    modelError,
    advancedOpen,
    setAdvancedOpen,
    path,
    yaml,
    advancedCatalog,
    advancedText: draftVersion.text,
    setAdvancedText,
    advancedDirty,
    advancedStale,
    discardAdvanced: () => {
      setInvalid(null);
      advanced.discard();
    },
    deleteTarget: deletion?.revision === revision ? deletion.target : null,
    setDeleteTarget: (target) => setDeletion(target ? { target, revision } : null),
    providerAction,
    providerNotice,
    pending,
    pendingIn: queued?.drop[0] ?? null,
    reveal,
    startAddProvider,
    startEditProvider,
    commitProvider,
    removeProvider,
    startAddModel,
    startEditModel,
    commitModel,
    removeModel,
    setDefaultModel,
    modelFast: (providerId, modelId) => modelFastState(options, source, scope, providerId, modelId, providerDirty || modelDirty || advancedDirty),
    testConnection,
    discoverModels,
    reloadCatalog: () => source.reload(scope),
    saveAdvanced,
  };
}
