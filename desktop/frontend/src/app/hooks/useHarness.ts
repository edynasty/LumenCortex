import { createContext, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { HarnessOption, HarnessSetting, HarnessView, Message, Session } from "../../types";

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

export function harnessName(id: string) {
  return id === "agy" ? "Antigravity" : id === "omp" ? "OMP" : id === "lcx" ? "LumenCortex" : id;
}

type Catalog = {
  owner: object;
  id: string;
  status: HarnessView["status"] | "checking";
  options: HarnessOption[];
  settings: HarnessSetting[];
  version?: string;
};

function empty(owner: object, id: string): Catalog {
  return { owner, id, status: "idle", options: [], settings: [] };
}

/** No passive launch. A draft selection, a refresh or an explicit setting change negotiates
 * the entire catalog. Session rows, never draft state or a preference, decide an existing pin. */
export function useHarness(workspace: string, generation: number, sessionId: string, session: Session | undefined, running: boolean, trusted: boolean, opening = false): HarnessControls {
  const pin = sessionId ? session?.harness || "lcx" : "";
  // Live choices belong to one process. A fast turn can skip the running render
  // altogether, so a changed durable row also requires fresh discovery.
  const blocked = running || session?.status === "running";
  const settled = !blocked && isExternal(session) ? session : undefined;
  const owner = useMemo(() => ({}), [workspace, generation, sessionId, pin, blocked, settled?.status, settled?.updatedAt]);
  const [stored, setStored] = useState(() => empty(owner, pin || "lcx"));
  const catalog = stored.owner === owner ? stored : empty(owner, pin || "lcx");
  const { id, options, settings } = catalog;
  const external = id !== "lcx";
  const latest = useRef({ owner, opening });
  latest.current = { owner, opening };
  const sequence = useRef(0);
  const reset = useCallback(() => {
    sequence.current++;
    setStored(empty(owner, pin || "lcx"));
  }, [owner, pin]);

  async function probe(next: string, changes: HarnessSetting[]) {
    if (blocked || (pin && next !== pin) || !workspace || latest.current.opening || latest.current.owner !== owner) return;
    const request = ++sequence.current;
    const base = empty(owner, next);
    if (next === "lcx") return setStored(base);
    if (next !== "omp" && next !== "agy") return setStored({ ...base, status: "protocol_error" });
    setStored({ ...base, status: "checking", options: next === id ? options : [] });
    try {
      const result = await bridge.probeHarness(sessionId, next, changes, generation);
      if (request !== sequence.current || latest.current.owner !== owner) return;
      if (result.harness !== next) return setStored({ ...base, status: "protocol_error" });
      const replacement = result.configOptions ?? [];
      // A model change can remove a thinking level or choose a different one. Never replay a
      // stale value or turn an unchosen server default into a user override.
      const accepted = changes.filter(({ id, value }) => replacement.some((o) => o.id === id && o.currentValue === value
        && o.options?.some((choice) => choice.value === value)));
      setStored({ ...base, status: result.status, version: result.version, options: replacement, settings: accepted });
    } catch {
      if (request === sequence.current && latest.current.owner === owner) setStored({ ...base, status: "protocol_error" });
    }
  }

  const cause = session?.status === "failed" ? session.cause?.kind : undefined;
  const failure = cause === "auth_required" || cause === "setup_required" || cause === "missing" || cause === "protocol_error" || cause === "untrusted"
    ? cause : undefined;
  const status = blocked ? "running" : !trusted && external ? "untrusted"
    : catalog.status === "idle" && failure ? failure : catalog.status;
  const ready = !opening && (!external || (status === "ready" && Boolean(workspace)));
  const acceptLiveOptions = useCallback((configOptions: HarnessOption[], version?: string) => {
    if (latest.current.owner !== owner || !blocked) return;
    setStored({ owner, id, status: "running", options: configOptions, settings: [], version });
  }, [blocked, owner, id]);

  return {
    id, external, status, options, settings, ready, version: catalog.version, pinned: Boolean(pin),
    needsStart: needsHarnessStart(session),
    select: (next: string) => { if (!pin) void probe(next, []); },
    refresh: () => void probe(id, []),
    change: (key: string, value: string) => {
      const selected = options.find((o) => o.id === key);
      if (!ready || !selected?.options?.some((item) => item.value === value) || selected.currentValue === value) return;
      // Core validates all supplied overrides against the replacement catalog. A thinking
      // level can belong only to the old model; let the new one report its own default.
      const modelChanged = selected.category === "model" || key === "model";
      const retain = settings.filter((item) => {
        if (item.id === key) return false;
        if (!modelChanged) return true;
        const category = options.find((o) => o.id === item.id)?.category;
        return ![item.id, category].some((kind) => kind === "thinking" || kind === "thought_level");
      });
      void probe(id, [...retain, { id: key, value }]);
    },
    acceptLiveOptions, reset,
  };
}

export type HarnessControls = Omit<Catalog, "owner"> & {
  external: boolean;
  pinned: boolean;
  needsStart: boolean;
  ready: boolean;
  select: (id: string) => void;
  refresh: () => void;
  change: (key: string, value: string) => void;
  acceptLiveOptions: (options: HarnessOption[], version?: string) => void;
  reset: () => void;
};
export const HarnessContext = createContext<(HarnessControls & { onTrust: () => void; busy: boolean }) | null>(null);
