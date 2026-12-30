import { createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { Identity, MuseAPI, MuseAccess, MuseRequest, Operation, Query } from "../../lib/muse-types";
import { museCopy as t } from "../../components/muse/copy";

export type Action = Exclude<Operation, Query> | "DispatchAnswerPermission";
type Input<K extends Operation> = MuseAPI[K][0];
type Output<K extends Operation> = MuseAPI[K][1];
const pendingKey = "lcx.muse.pending";

// Keep only the receipt address, never a prompt, answer, memory or token.
function pendingReceipt(): Identity | null {
  const text = sessionStorage.getItem(pendingKey);
  if (!text) return null;
  try {
    const value = JSON.parse(text);
    if (typeof value.id === "string" && typeof value.namespace === "string") return value;
  } catch { /* An unreadable address cannot authorize a replay. */ }
  return null;
}

export function useMuseConnection() {
  const [access, setAccess] = useState<MuseAccess>();
  const [offline, setOffline] = useState(false);
  const seq = useRef(0);
  const connect = useCallback(async () => {
    const id = ++seq.current;
    try {
      const next = await bridge.museAccess();
      if (id !== seq.current) return;
      setOffline(false);
      setAccess(previous => previous?.generation === next.generation ? previous : next);
    } catch {
      if (id !== seq.current) return;
      setAccess(undefined);
      setOffline(true);
    }
  }, []);
  useEffect(() => {
    void connect();
    window.addEventListener("focus", connect);
    // Even if no operation is currently permitted, detect newly granted
    // access. An inactive window does not keep private snapshots warm.
    const timer = window.setInterval(() => { if (document.hasFocus()) void connect(); }, 30000);
    return () => { ++seq.current; window.clearInterval(timer); window.removeEventListener("focus", connect); };
  }, [connect]);
  return { access, offline, connect };
}

export interface MuseController {
  access: MuseAccess;
  revision: number;
  changed(): void;
  reload(): void;
  act<K extends Action>(operation: K, body: Input<K>): Promise<Output<K> | undefined>;
  missing(operation: Operation): string;
  busy: boolean;
  pending: Identity | null;
  reconcile(): Promise<void>;
  error: string;
  notice: string;
}

export function useMuseController(access: MuseAccess, connect: () => Promise<void>): MuseController {
  const [revision, refresh] = useState(0);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(pendingReceipt);
  const lock = useRef(false);
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  useEffect(() => {
    const focus = () => refresh(x => x + 1);
    window.addEventListener("focus", focus);
    return () => window.removeEventListener("focus", focus);
  }, []);
  const changed = useCallback(() => { void connect(); }, [connect]);
  const reload = useCallback(() => { refresh(x => x + 1); }, []);
  const missing = (op: Operation) => access.missing[op]?.join(", ") ?? "";
  const remember = (id: Identity | null) => {
    if (id) sessionStorage.setItem(pendingKey, JSON.stringify(id));
    else sessionStorage.removeItem(pendingKey);
    setPending(id);
  };
  const reconcile = async () => {
    if (!pending || lock.current) return;
    lock.current = true; setBusy(true);
    try {
      const r = await bridge.museCall({ generation: access.generation, operation: "Receipt", body: pending });
      if (!mounted.current) return;
      if (r.code) { setError(t.failure(r.code)); return; }
      const rec = r.data as Output<"Receipt">;
      if (rec.phase === "rejected" || (rec.phase === "settled" && rec.outcome)) {
        remember(null); setError(rec.outcome === "outcome_unknown" ? t.inspectFirst : "");
        setNotice(t.receipt + t.state(rec.outcome || rec.phase)); reload();
      } else setError(t.uncertain);
    } catch { setError(t.uncertain); }
    finally { lock.current = false; setBusy(false); }
  };
  async function act<K extends Action>(operation: K, body: Input<K>): Promise<Output<K> | undefined> {
    const live = operation === "DispatchAnswerPermission";
    if (lock.current || (pending && !live) || missing(operation)) return;
    lock.current = true; setBusy(true); setError(""); setNotice("");
    try {
      const commandId = live ? undefined : crypto.randomUUID();
      if (commandId) remember({ namespace: access.namespace, id: commandId });
      const request = { generation: access.generation, operation, body, commandId } as MuseRequest;
      const result = await bridge.museCall(request);
      if (!mounted.current) return;
      if (!live && !result.unconfirmed) remember(null);
      if (result.code || result.unconfirmed) {
        setError(result.unconfirmed ? t.uncertain : t.failure(result.code));
        if (result.code === "CONNECTION_CHANGED" || result.code === "PERMISSION_DENIED") changed();
        reload(); return;
      }
      setNotice(t.committed); reload();
      return result.data as Output<K>;
    } catch { setError(live ? t.liveLost : t.uncertain); }
    finally { lock.current = false; setBusy(false); }
  }
  return { access, revision, changed, reload, act, missing, busy, pending, reconcile, error, notice };
}

export const MuseContext = createContext<MuseController | null>(null);
export function useMuse() {
  const value = useContext(MuseContext);
  if (!value) throw new Error("MuseContext");
  return value;
}

type ReadOp = Exclude<Query, "DispatchAnswerPermission">;
export type MuseQuery<T> = { data?: T; error?: string; loading: boolean; refreshing: boolean };
// The request key includes principal generation, record and page. Never render
// data from a previous key while waiting for the effect's cleanup to run.
export function useMuseQuery<K extends ReadOp>(operation: K, body: Input<K> | null, poll = 0,
  follow?: (page: Output<K>) => { after: string } | { cursor: string } | undefined): MuseQuery<Output<K>> {
  const { access, revision, changed, missing } = useMuse();
  const blocked = missing(operation);
  const key = body && !blocked ? JSON.stringify({ generation: access.generation, operation, body }) : "";
  const [state, set] = useState<{ key: string; revision?: number; data?: Output<K>; error?: string }>({ key: "" });
  useEffect(() => {
    if (!key) { set({ key }); return; }
    let active = true;
    let timer: number | undefined;
    let last: string | undefined;
    const load = async () => {
      try {
        // A linked decision may not be on the first page. Start each refresh
        // from the beginning, following only a cursor, never a new principal
        // or operation. Discard intermediate pages and stop on unmount.
        const request = JSON.parse(key) as MuseRequest;
        let r = await bridge.museCall(request);
        if (follow) {
          const seen = new Set<string>();
          while (active && !r.code) {
            const next = follow(r.data as Output<K>);
            if (!next) break;
            const cursor = "after" in next ? next.after : next.cursor;
            if (seen.has(cursor)) { r = { code: "INVALID_ARGUMENT" }; break; }
            seen.add(cursor);
            r = await bridge.museCall({ ...request, body: { ...request.body, ...next } } as MuseRequest);
          }
        }
        if (!active) return;
        if (r.code) {
          last = undefined;
          set({ key, revision, error: t.failure(r.code) });
          if (r.code === "CONNECTION_CHANGED" || r.code === "PERMISSION_DENIED") changed();
          if (poll && ["UNAVAILABLE", "INTERNAL", "CONNECTION_CHANGED"].includes(r.code)) timer = window.setTimeout(load, Math.max(5000, poll));
          return;
        }
        const serialized = poll ? JSON.stringify(r.data) : undefined;
        if (!poll || serialized !== last) set({ key, revision, data: r.data as Output<K> });
        last = serialized;
        if (poll) timer = window.setTimeout(load, document.hasFocus() ? poll : Math.max(poll, 30000));
      } catch {
        if (!active) return;
        last = undefined;
        set({ key, revision, error: t.offline }); changed();
        if (poll) timer = window.setTimeout(load, Math.max(5000, poll));
      }
    };
    void load();
    return () => { active = false; window.clearTimeout(timer); };
  }, [key, revision, changed, poll, follow]);
  const current = key && state.key === key ? state : undefined;
  return { data: current?.data, error: body && blocked ? t.missing + blocked : current?.error, loading: !!key && !current,
    refreshing: !!key && !!current && current.revision !== revision };
}
