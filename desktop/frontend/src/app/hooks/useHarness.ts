import { createContext, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { coreErrorKey } from "../../lib/core-errors";
import type { HarnessCatalogEntry, HarnessDescriptor, HarnessOption, HarnessSetting, HarnessView, Message, Session } from "../../types";

export function isExternal(session?: Session) {
  return Boolean(session?.harness && session.harness !== "lcx");
}

export function needsHarnessStart(session?: Session) {
  return isExternal(session) && session?.status === "created";
}

// An assistant at the end of a stale page can belong to the previous turn. Only a
// newer answer after this run's user message supersedes its live projection.
export function useLiveAnswerCommitted(runId: string | undefined, last: Message | undefined) {
  const prompt = useRef<{ runId: string; seq: number } | undefined>(undefined);
  useEffect(() => {
    if (!runId) prompt.current = undefined;
    else if (last?.role === "user") prompt.current = { runId, seq: last.seq };
  }, [runId, last]);
  const user = prompt.current;
  return last?.role === "assistant" && user !== undefined && user.runId === runId && last.seq > user.seq;
}

export function harnessName(id: string, registry?: HarnessDescriptor[]) {
  return id === "lcx" ? "LumenCortex" : registry?.find((item) => item.id === id)?.label || id;
}

// Match the ACP option kinds for both picker labels and model-dependent overrides.
export function harnessOptionKind(id: string, category?: string) {
  if (category === "model" || category === "mode" || category === "thought_level") return category;
  if (category === "thinking") return "thought_level";
  if (id === "model" || id === "mode") return id;
  if (id === "thinking" || id === "thought_level" || id === "effort") return "thought_level";
}

function trustRefused(error: unknown) {
  const message = String(error);
  return /^(?:Error: )?WORKSPACE_UNTRUSTED:/.test(message) || coreErrorKey(message) === "untrustedWorkspace";
}

export const HarnessRegistryContext = createContext<HarnessDescriptor[]>([]);

type Registry = {
  registry: HarnessDescriptor[];
  registryFailed: boolean;
  reloadRegistry: () => void;
};

// The registry is host configuration, not agent discovery. Never carry a login command across
// a trust/config change or a reopen of the same path, even while the next list is in flight.
function useRegistry(scope: object, workspace: string, generation: number, opening: boolean): Registry {
  const [retry, setRetry] = useState(0);
  const [result, setResult] = useState<{ scope: object; rows: HarnessDescriptor[]; failed: boolean }>();
  useEffect(() => {
    if (!workspace || opening) return;
    let live = true;
    void (async () => {
      try {
        const rows = await bridge.listHarnesses(generation);
        if (live) setResult({ scope, rows: rows ?? [], failed: !rows?.length });
      } catch {
        // A legacy Host has no registry. Do not guess what it supports or invent commands.
        if (live) setResult({ scope, rows: [], failed: true });
      }
    })();
    return () => { live = false; };
  }, [scope, workspace, generation, opening, retry]);
  const current = result?.scope === scope && !opening ? result : undefined;
  return { registry: current?.rows ?? [], registryFailed: Boolean(current?.failed), reloadRegistry: () => setRetry((n) => n + 1) };
}

type Refresh = "stale" | "all";
const noEntries: HarnessCatalogEntry[] = [];
type Directory = {
  entries: HarnessCatalogEntry[];
  refreshing?: Refresh;
  failed?: boolean;
  denied?: boolean;
};

// This is a projection of one bounded Host snapshot, not a second cache or a session's settings.
// A read may fill the list while a refresh is pending, but never after the refresh has landed.
function useDraftCatalog(scope: object, generation: number, enabled: boolean) {
  const [snapshot, setSnapshot] = useState<Directory & { scope: object }>();
  const active = useRef<{
    scope: object; request: number; refreshing?: Refresh; refreshed?: boolean; denied?: boolean;
    discovered: Map<string, HarnessCatalogEntry>;
  }>();
  const load = useCallback(async (refresh: "" | Refresh) => {
    const cycle = active.current;
    if (!cycle || cycle.scope !== scope || cycle.denied) return;
    if (refresh) {
      if (cycle.refreshing === "all" || cycle.refreshing === refresh) return;
      cycle.refreshing = refresh;
      cycle.discovered.clear();
      setSnapshot((prev) => ({ scope, entries: prev?.scope === scope ? prev.entries : noEntries, refreshing: refresh }));
    }
    const request = ++cycle.request;
    const current = () => active.current === cycle && !cycle.denied && (refresh ? cycle.request === request : !cycle.refreshed);
    try {
      const rows = await bridge.harnessCatalog(refresh, generation);
      if (!current()) return;
      // An explicit discovery completed while this batch was in flight. Prefer its peer's view.
      const entries = cycle.discovered.size ? [
        ...(rows ?? []).filter((row) => !cycle.discovered.has(row.harness)), ...cycle.discovered.values(),
      ] : rows ?? noEntries;
      setSnapshot({ scope, entries, refreshing: refresh ? undefined : cycle.refreshing });
    } catch (error) {
      if (!current()) return;
      const denied = trustRefused(error);
      cycle.denied = denied;
      const refreshing = refresh || denied ? undefined : cycle.refreshing;
      setSnapshot((prev) => ({ scope, entries: !denied && prev?.scope === scope ? prev.entries : noEntries,
        refreshing, failed: !denied && !refreshing, denied }));
    } finally {
      if (refresh && current()) {
        cycle.refreshed = true;
        cycle.refreshing = undefined;
      }
    }
  }, [scope, generation]);
  useEffect(() => {
    if (!enabled) return;
    active.current = { scope, request: 0, discovered: new Map() };
    void load("");
    return () => { active.current = undefined; };
  }, [enabled, scope, load]);
  function discovered(view: HarnessView, label: string) {
    const cycle = active.current;
    if (!cycle || cycle.scope !== scope || cycle.denied) return;
    const { harness, status, version, configOptions } = view;
    if (status === "untrusted") {
      cycle.denied = true;
      setSnapshot({ scope, entries: noEntries, denied: true });
      return;
    }
    const row = { harness, label, status, version, configOptions };
    cycle.discovered.set(harness, row);
    setSnapshot((prev) => {
      const base = prev?.scope === scope ? prev : { scope, entries: noEntries };
      return { ...base, entries: [...base.entries.filter((entry) => entry.harness !== harness), row] };
    });
  }
  const directory: Directory = enabled && snapshot?.scope === scope ? snapshot : { entries: noEntries };
  return { directory, load, discovered };
}

type Catalog = {
  owner: { selection: object };
  id: string;
  status: HarnessView["status"] | "checking";
  options: HarnessOption[];
  // Only unsent, explicit choices cross the prompt boundary. Core owns all confirmed settings.
  settings: HarnessSetting[];
  version?: string;
};

function empty(owner: Catalog["owner"], id: string): Catalog {
  return { owner, id, status: "idle", options: [], settings: [] };
}

function fromView(base: Catalog, view: HarnessView, passive: boolean): Catalog {
  if (view.harness !== base.id) return { ...empty(base.owner, base.id), status: "protocol_error" };
  const confirmed = view.settings ?? [];
  const rows = view.configOptions ?? [];
  const options = confirmed.length ? rows.map((item) => {
    const saved = confirmed.find((s) => s.id === item.id);
    return saved && saved.value !== item.currentValue ? { ...item, currentValue: saved.value } : item;
  }) : rows;
  // A daemon restart can leave only durable settings. Show those read-only until refresh;
  // never synthesize selectable values or turn a displayed default into an override.
  for (const { id, value } of confirmed) {
    if (!options.some((item) => item.id === id)) options.push({ id, name: id, currentValue: value });
  }
  const settings = base.settings.filter(({ id, value }) => options.some((item) =>
    item.id === id && (item.currentValue !== value || harnessOptionKind(id, item.category) === "model") &&
    item.options?.some((choice) => choice.value === value)));
  const settled = passive && ["idle", "failed", "completed", "interrupted"].includes(view.status);
  return { ...base, options, settings, version: view.version, status: settled ? "idle" : view.status };
}

// Snapshot values may be from another conversation. Do not present its permissions as chosen
// or drop an explicit override merely because it happens to match such a value.
function fromDirectory(base: Catalog, entry: HarnessCatalogEntry): Catalog {
  const configOptions = entry.configOptions?.map((option) => {
    if (harnessOptionKind(option.id, option.category) === "model") return option;
    const active = base.options.find((known) => known.id === option.id && known.options === option.options);
    return active ?? { ...option, currentValue: "" };
  });
  const next = fromView(base, { harness: entry.harness, version: entry.version, configOptions, status: "ready" }, false);
  // The model displayed on a cached route may differ from the next process's default.
  const model = next.options.find((option) => harnessOptionKind(option.id, option.category) === "model");
  if (model?.currentValue && model.options?.some((choice) => choice.value === model.currentValue) &&
    !next.settings.some((item) => item.id === model.id)) {
    return withChoice(next, model, model.currentValue, true);
  }
  return next;
}

function withChoice(current: Catalog, selected: HarnessOption, value: string, explicitModel = false): Catalog {
  const { id } = selected;
  const model = harnessOptionKind(id, selected.category) === "model";
  const override = current.settings.find((item) => item.id === id);
  const changed = (override?.value ?? selected.currentValue) !== value;
  if (model && !changed && (!explicitModel || override)) return current;
  const settings = current.settings.filter((item) => {
    if (item.id === id) return false;
    return !model || !changed || harnessOptionKind(item.id, current.options.find((o) => o.id === item.id)?.category) !== "thought_level";
  });
  // A cached default is not a promise about the default at Start. Send the exact model clicked.
  if (explicitModel || selected.currentValue !== value) settings.push({ id, value });
  return { ...current, settings };
}

/** Bound conversations can send with no catalog at all; a state read enriches the controls
 * without gating Changes or a follow-up. Only new drafts can open the shared model directory. */
export function useHarness(workspace: string, generation: number, sessionId: string, session: Session | undefined,
  running: boolean, trusted: boolean, opening = false, configKey?: string): HarnessControls {
  const pin = sessionId ? session?.harness || "lcx" : "";
  const blocked = running || session?.status === "running";
  const scope = useMemo(() => ({}), [workspace, generation, trusted, configKey, opening]);
  const registry = useRegistry(scope, workspace, generation, opening);
  const selection = useMemo(() => ({}), [workspace, generation, sessionId, pin]);
  const settledStatus = blocked ? undefined : session?.status;
  const owner = useMemo(() => ({ selection }), [selection, scope, blocked, settledStatus]);
  const { directory, load, discovered } = useDraftCatalog(owner, generation, Boolean(workspace && trusted && !pin && !blocked && !opening));
  const [stored, setStored] = useState(() => empty(owner, pin || "lcx"));
  // Changing trust or configuration invalidates discovery, not the selected executor. Never
  // silently send an existing external draft to a native model while the registry reloads.
  const sameDraft = !pin && stored.owner.selection === selection;
  const catalog = stored.owner === owner && !directory.denied ? stored : empty(owner, pin || (sameDraft ? stored.id : "lcx"));
  const { id, settings } = catalog;
  const external = id !== "lcx";
  const latest = useRef({ owner, opening });
  latest.current = { owner, opening };
  const sequence = useRef(0);
  const reset = useCallback(() => {
    sequence.current++;
    setStored(empty(owner, pin || "lcx"));
  }, [owner, pin]);

  // A fast turn need not have a running render. Its durable timestamp still invalidates
  // the read. A later refresh, user edit or selection always wins over an older response.
  useEffect(() => {
    if (!workspace || !trusted || opening || blocked || !pin || pin === "lcx") return;
    const request = ++sequence.current;
    let live = true;
    void (async () => {
      try {
        const view = await bridge.harnessState(sessionId);
        if (!live || latest.current.owner !== owner || request !== sequence.current) return;
        setStored((current) => fromView(current.owner === owner ? current : empty(owner, pin), view, true));
      } catch (error) {
        if (!live || latest.current.owner !== owner || request !== sequence.current) return;
        // A missing projection is not an instruction to start a process. A trust refusal,
        // however, wins even if the workspace's cached configuration still says trusted.
        if (trustRefused(error)) setStored({ ...empty(owner, pin), status: "untrusted" });
      }
    })();
    return () => { live = false; };
  }, [workspace, owner, trusted, opening, blocked, pin, sessionId, session?.updatedAt]);

  // Coalesce probes during fast switching. Settled results belong to the directory, so a later
  // batch never competes with an older, independently cached promise for the same executor.
  const drafts = useMemo(() => new Map<string, Promise<HarnessView>>(), [owner]);
  async function probe(next: string, refresh: boolean) {
    if (blocked || (pin && next !== pin) || !workspace || latest.current.opening || latest.current.owner !== owner) return;
    if (next !== "lcx" && !pin && !registry.registry.some((item) => item.id === next)) return;
    if (!refresh && id === next) return;
    const request = ++sequence.current;
    const base = next === id ? catalog : empty(owner, next);
    if (next === "lcx" || !trusted || directory.denied) return setStored(base);
    const cached = !pin && !refresh && directory.entries.find((entry) => entry.harness === next);
    if (cached && cached.status === "ready") return setStored(fromDirectory(base, cached));
    setStored({ ...base, status: "checking" });
    let pending: Promise<HarnessView> | undefined;
    try {
      pending = (!pin && !refresh && drafts.get(next)) || bridge.probeHarness(sessionId, next, [], generation);
      if (!pin) {
        drafts.delete(next);
        if (drafts.size >= 3) drafts.delete(drafts.keys().next().value!);
        drafts.set(next, pending);
      }
      const view = await pending;
      if (request !== sequence.current || latest.current.owner !== owner || latest.current.opening) return;
      const updated = fromView(base, view, false);
      if (!pin) discovered(view.harness === next ? view : { harness: next, status: "protocol_error" }, harnessName(next, registry.registry));
      setStored(updated);
    } catch (error) {
      if (request === sequence.current && latest.current.owner === owner) {
        const status = trustRefused(error) ? "untrusted" : "protocol_error";
        if (!pin) discovered({ harness: next, status }, harnessName(next, registry.registry));
        setStored({ ...(status === "untrusted" ? empty(owner, next) : base), status });
      }
    } finally {
      if (pending && drafts.get(next) === pending) drafts.delete(next);
    }
  }

  const cause = session?.status === "failed" ? session.cause?.kind : undefined;
  const failure = cause === "auth_required" || cause === "setup_required" || cause === "missing" || cause === "resume_unsupported" ? cause : undefined;
  // Refreshing inventory never re-selects a model. If this peer disappeared, keep the draft
  // on it and block sending until it is available again or the user chooses another route.
  const availability = !pin && external && catalog.status === "ready"
    ? directory.entries.find((entry) => entry.harness === id)?.status ?? "registered" : undefined;
  const status = blocked ? "running" : (!trusted || directory.denied) && external ? "untrusted"
    : availability === "registered" ? "idle" : availability ?? (catalog.status === "idle" && failure ? failure : catalog.status);
  const needsStart = needsHarnessStart(session);
  const canInteract = Boolean(workspace && trusted && !opening && !directory.denied && status !== "untrusted");
  const ready = external ? canInteract && !blocked && (status === "ready" || Boolean(pin && !needsStart && status === "idle")) : !opening;
  const options = useMemo(() => settings.length ? catalog.options.map((item) => {
    const override = settings.find((s) => s.id === item.id);
    return override ? { ...item, currentValue: override.value } : item;
  }) : catalog.options, [catalog.options, settings]);
  const acceptLiveOptions = useCallback((configOptions: HarnessOption[], version?: string) => {
    if (latest.current.owner !== owner || !blocked || !trusted) return;
    setStored({ owner, id, status: "running", options: configOptions, settings: [], version });
  }, [blocked, owner, id, trusted]);

  return {
    ...registry, id, external, status, options, settings, ready, canInteract, version: catalog.version, pinned: Boolean(pin), needsStart,
    select: (next: string) => { if (!pin) void probe(next, false); },
    directory,
    refreshCatalog: (refresh) => {
      if (canInteract && !pin && !blocked && latest.current.owner === owner && !latest.current.opening) void load(refresh);
    },
    selectModel: (next, key, value) => {
      if (pin || !canInteract || blocked || latest.current.owner !== owner || latest.current.opening) return;
      const entry = directory.entries.find((row) => row.harness === next);
      const selected = entry?.configOptions?.find((option) => option.id === key && harnessOptionKind(key, option.category) === "model");
      if (!entry || entry.status !== "ready" || !selected?.options?.some((choice) => choice.value === value)) return;
      // Commit the executor and override together. Neither an old single-peer probe nor a
      // background catalog refresh may commit a different draft between those operations.
      sequence.current++;
      const base = next === id ? catalog : empty(owner, next);
      setStored(withChoice(fromDirectory(base, entry), selected, value, true));
    },
    refresh: () => { if (trusted && external && status !== "checking") void probe(id, true); },
    change: (key, value) => {
      if (!ready || latest.current.owner !== owner || latest.current.opening) return;
      const selected = catalog.options.find((item) => item.id === key);
      if (!selected?.options?.some((item) => item.value === value)) return;
      sequence.current++;
      setStored((current) => {
        if (current.owner !== owner || current.id !== id || current.options !== catalog.options) return current;
        return withChoice(current, selected, value, !pin && harnessOptionKind(selected.id, selected.category) === "model");
      });
    },
    submitted: () => {
      if (!settings.length) return;
      setStored((current) => {
        if (current.owner !== owner || current.id !== id) return current;
        // Entries are immutable. Even an edit to the same key while awaiting a receipt has
        // its own identity and must not be consumed by the older send.
        return { ...current, settings: current.settings.filter((item) => !settings.includes(item)) };
      });
    },
    acceptLiveOptions, reset,
  };
}

export type HarnessControls = Omit<Catalog, "owner"> & Registry & {
  external: boolean;
  pinned: boolean;
  needsStart: boolean;
  ready: boolean;
  canInteract: boolean;
  select: (id: string) => void;
  directory: Directory;
  refreshCatalog: (refresh: Refresh) => void;
  selectModel: (harness: string, key: string, value: string) => void;
  refresh: () => void;
  change: (key: string, value: string) => void;
  submitted: () => void;
  acceptLiveOptions: (options: HarnessOption[], version?: string) => void;
  reset: () => void;
};
export const HarnessContext = createContext<(HarnessControls & { onTrust: () => void; busy: boolean }) | null>(null);
