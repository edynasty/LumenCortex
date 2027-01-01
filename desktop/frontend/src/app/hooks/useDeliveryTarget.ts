import { createContext, useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { DeliveryAccess, RecoveryCommandRef, WorktreesVerifyApplyView } from "../../types";

export type Attached = DeliveryAccess & { generation: number };
type Result =
  | { kind: "apply"; value: WorktreesVerifyApplyView }
  | { kind: "hold"; id: string }
  | { kind: "respawn"; accepted: boolean };
type Snapshot = { access: Attached; pending?: WorktreesVerifyApplyView | null };

// Owned by the page, not by an order or an expandable row. A lost reply
// permits only an explicit read of authoritative state, never a second send.
export function useDeliveryTarget(workspace: string, generation?: number, readPending = true) {
  const scope = JSON.stringify([workspace, generation]);
  const [snapshot, set] = useState<Snapshot & { scope: string }>();
  const [result, finish] = useState<{ owner: Attached; result?: Result; unknown?: boolean }>();
  const [loading, wait] = useState(false);
  const [failure, fail] = useState(false);
  const [busy, block] = useState(false);
  const lock = useRef("");
  const seq = useRef(0);
  const refresh = useCallback(async () => {
    if (!workspace) return;
    if (lock.current && lock.current === scope) return;
    const token = ++seq.current;
    wait(true);
    fail(false);
    try {
      let g = generation;
      if (!g) {
        const state = await bridge.state();
        if (state.workspace !== workspace) throw Error();
        g = state.workspaceGeneration;
      }
      if (!g) throw Error();
      const access = { ...(await bridge.deliveryAccess(g)), generation: g };
      const pending = readPending && access.pending ? await bridge.pendingWorktreeApply(g).catch(() => undefined) : undefined;
      if (token === seq.current) set({ scope, access, pending });
    } catch {
      if (token === seq.current) {
        set(undefined);
        fail(true);
      }
    } finally {
      if (token === seq.current) wait(false);
    }
  }, [workspace, generation, scope, readPending]);
  useEffect(() => {
    void refresh();
    window.addEventListener("focus", refresh);
    return () => {
      ++seq.current;
      window.removeEventListener("focus", refresh);
    };
  }, [refresh]);
  const current = snapshot?.scope === scope ? snapshot : undefined;
  const active = useRef(current);
  useEffect(() => {
    active.current = current;
    return () => {
      active.current = undefined;
    };
  }, [current]);
  const access = current?.access;
  const last =
    result &&
    access &&
    result.owner.generation === access.generation &&
    result.owner.commandNamespace === access.commandNamespace &&
    result.owner.workspaceId === access.workspaceId
      ? result
      : undefined;
  async function run(send: (generation: number, ref: RecoveryCommandRef) => Promise<Result>) {
    if (!access?.commandNamespace || loading || lock.current || last?.unknown || current !== active.current) return;
    lock.current = scope;
    block(true);
    const token = ++seq.current;
    const ref = { commandNamespace: access.commandNamespace, commandId: crypto.randomUUID() };
    try {
      const value = await send(access.generation, ref);
      // A direct response omits the command address; a refusal hint
      // instead identifies an older, possibly retired command.
      if (
        value.kind === "apply" &&
        (value.value.state === "partial" || value.value.state === "outcome_unknown") &&
        !value.value.namespace &&
        !value.value.commandId
      ) {
        value.value = { ...value.value, namespace: ref.commandNamespace, commandId: ref.commandId };
      }
      if (token === seq.current) finish({ owner: access, result: value });
    } catch {
      if (token === seq.current) finish({ owner: access, unknown: true });
    } finally {
      lock.current = "";
      block(false);
      if (token === seq.current) void refresh();
    }
  }
  const prior = last?.result?.kind === "apply" ? last.result.value : undefined;
  const unresolved = prior && (prior.state === "partial" || prior.state === "outcome_unknown") ? prior : undefined;
  return {
    access,
    pending: current?.pending ?? (access?.pending && unresolved ? unresolved : current?.pending),
    loading,
    failure,
    busy,
    result: last?.result,
    unknown: last?.unknown,
    run,
    refresh,
    checked: () => {
      finish(undefined);
      void refresh();
    },
  };
}
export type Target = ReturnType<typeof useDeliveryTarget>;
export const TargetContext = createContext<Target | null>(null);
