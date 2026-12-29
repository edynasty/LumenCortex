import { createContext, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { coreErrorKey } from "../../lib/core-errors";
import type { HarnessDescriptor, HarnessOption, HarnessSetting, HarnessView, Message, Session } from "../../types";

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
  if (category === "model" || id === "model") return "model";
  if (category === "mode" || id === "mode") return "mode";
  if (category === "thought_level" || category === "thinking" || id === "thinking" || id === "thought_level" || id === "effort") return "thought_level";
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
  const options = (view.configOptions ?? []).map((item) => {
    const saved = confirmed.find((s) => s.id === item.id);
    return saved && saved.value !== item.currentValue ? { ...item, currentValue: saved.value } : item;
  });
  // A daemon restart can leave only durable settings. Show those read-only until refresh;
  // never synthesize selectable values or turn a displayed default into an override.
  for (const { id, value } of confirmed) {
    if (!options.some((item) => item.id === id)) options.push({ id, name: id, currentValue: value });
  }
  const settings = base.settings.filter(({ id, value }) => options.some((item) =>
    item.id === id && item.currentValue !== value && item.options?.some((choice) => choice.value === value)));
  const settled = passive && ["idle", "failed", "completed", "interrupted"].includes(view.status);
  return { ...base, options, settings, version: view.version, status: settled ? "idle" : view.status };
}

/** Selection and explicit refresh are the only launches. Bound conversations can send with no
 * catalog at all; a state read enriches the controls without gating Changes or a follow-up. */
export function useHarness(workspace: string, generation: number, sessionId: string, session: Session | undefined,
  running: boolean, trusted: boolean, opening = false, configKey?: string): HarnessControls {
  const pin = sessionId ? session?.harness || "lcx" : "";
  const blocked = running || session?.status === "running";
  const scope = useMemo(() => ({}), [workspace, generation, trusted, configKey]);
  const registry = useRegistry(scope, workspace, generation, opening);
  const selection = useMemo(() => ({}), [workspace, generation, sessionId, pin]);
  const settledStatus = blocked ? undefined : session?.status;
  const owner = useMemo(() => ({ selection }), [selection, scope, blocked, settledStatus]);
  const [stored, setStored] = useState(() => empty(owner, pin || "lcx"));
  // Changing trust or configuration invalidates discovery, not the selected executor. Never
  // silently send an existing external draft to a native model while the registry reloads.
  const sameDraft = !pin && stored.owner.selection === selection;
  const catalog = stored.owner === owner ? stored : empty(owner, pin || (sameDraft ? stored.id : "lcx"));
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

  // A few recently selected draft catalogs (including in-flight probes) are enough to switch
  // back and forth without starting another child. Never cache live session projections here.
  const drafts = useMemo(() => new Map<string, Promise<HarnessView>>(), [scope]);
  async function probe(next: string, refresh: boolean) {
    if (blocked || (pin && next !== pin) || !workspace || latest.current.opening || latest.current.owner !== owner) return;
    if (next !== "lcx" && !pin && !registry.registry.some((item) => item.id === next)) return;
    if (!refresh && id === next) return;
    const request = ++sequence.current;
    const base = next === id ? catalog : empty(owner, next);
    if (next === "lcx" || !trusted) return setStored(base);
    setStored({ ...base, status: "checking" });
    try {
      const pending = (!pin && !refresh && drafts.get(next)) || bridge.probeHarness(sessionId, next, [], generation);
      if (!pin) {
        drafts.delete(next);
        if (drafts.size >= 3) drafts.delete(drafts.keys().next().value!);
        drafts.set(next, pending);
      }
      const view = await pending;
      if (request === sequence.current && latest.current.owner === owner) setStored(fromView(base, view, false));
    } catch (error) {
      if (request === sequence.current && latest.current.owner === owner) {
        setStored(trustRefused(error) ? { ...empty(owner, next), status: "untrusted" } : { ...base, status: "protocol_error" });
      }
    }
  }

  const cause = session?.status === "failed" ? session.cause?.kind : undefined;
  const failure = cause === "auth_required" || cause === "setup_required" || cause === "missing" || cause === "resume_unsupported" ? cause : undefined;
  const status = blocked ? "running" : !trusted && external ? "untrusted"
    : catalog.status === "idle" && failure ? failure : catalog.status;
  const needsStart = needsHarnessStart(session);
  const canInteract = Boolean(workspace && trusted && !opening && status !== "untrusted");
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
    refresh: () => { if (trusted && external && status !== "checking") void probe(id, true); },
    change: (key, value) => {
      if (!ready || latest.current.owner !== owner || latest.current.opening) return;
      const selected = catalog.options.find((item) => item.id === key);
      if (!selected?.options?.some((item) => item.value === value)) return;
      sequence.current++;
      setStored((current) => {
        if (current.owner !== owner || current.id !== id || current.options !== catalog.options) return current;
        const model = harnessOptionKind(key, selected.category) === "model";
        if (model && (current.settings.find((item) => item.id === key)?.value ?? selected.currentValue) === value) return current;
        const next = current.settings.filter((item) => {
          if (item.id === key) return false;
          return !model || harnessOptionKind(item.id, current.options.find((o) => o.id === item.id)?.category) !== "thought_level";
        });
        if (selected.currentValue !== value) next.push({ id: key, value });
        return { ...current, settings: next };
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
  refresh: () => void;
  change: (key: string, value: string) => void;
  submitted: () => void;
  acceptLiveOptions: (options: HarnessOption[], version?: string) => void;
  reset: () => void;
};
export const HarnessContext = createContext<(HarnessControls & { onTrust: () => void; busy: boolean }) | null>(null);
