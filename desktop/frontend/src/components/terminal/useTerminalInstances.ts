import { useCallback, useRef, useState } from "react";
import type { StartTerminal, TerminalCheckout } from "./types";

/** Core keeps at most this many shells per window (terminal.go `maxTerminals`). */
export const MAX_TERMINALS = 8;

export type TerminalStatus = "starting" | "running" | "exited" | "failed";

/** One terminal tab: its shell is started, written to and closed by its TerminalView. */
export type TerminalInstance = {
  /** The tab's identity for React, focus and status updates; never a pty id. */
  key: number;
  /** The smallest number no other open tab has when it was added: its label, stable while it lives. */
  ordinal: number;
  /** Where its shell started; a shell never changes directory. */
  checkout: TerminalCheckout;
  start: StartTerminal;
  /** Bumped by "New terminal": the shell is replaced in place, in the IDE's checkout of the moment. */
  restart: number;
  status: TerminalStatus;
  exitCode: number;
  error: string;
};

/** What a view reports about its shell. */
export type TerminalUpdate = Partial<Pick<TerminalInstance, "status" | "exitCode" | "error">>;

/** The instance that should take the keyboard; a new `tick` asks again. */
export type TerminalFocus = { key: number; tick: number };

type Target = { checkout: TerminalCheckout; start: StartTerminal };
/** What the terminals belong to: a change of any part is a new generation. */
export type TerminalOwner = { workspace: string; generation?: number; open: boolean };
type State = { owner: TerminalOwner; instances: TerminalInstance[]; active: number; focus: TerminalFocus };

let lastKey = 0;

function createInstance(instances: TerminalInstance[], target: Target): TerminalInstance {
  let ordinal = 1;
  while (instances.some((instance) => instance.ordinal === ordinal)) ordinal += 1;
  lastKey += 1;
  return { key: lastKey, ordinal, ...target, restart: 0, status: "starting", exitCode: 0, error: "" };
}

/** A workspace's terminals: one shell once a workspace is open; the focus request is carried over, so a
 *  shell started by a workspace switch does not take the keyboard. */
function generation(owner: TerminalOwner, target: Target, focus: TerminalFocus): State {
  const instances = owner.open ? [createInstance([], target)] : [];
  return { owner, instances, active: instances[0]?.key ?? 0, focus };
}

/**
 * The bottom panel's terminals (DT-03g): up to MAX_TERMINALS tabs, one shown at a time. Hiding the
 * panel keeps every shell; another workspace or workspace generation (reopening the same path too) is
 * a new generation: Core has already closed the old generation's shells (app.go CloseOwnedBefore), so
 * they are dropped, and their views make sure no late start, write or resize reaches Core for them.
 */
export function useTerminalInstances(owner: TerminalOwner, target: Target) {
  const targetRef = useRef(target);
  targetRef.current = target;
  const [state, setState] = useState(() => generation(owner, target, { key: 0, tick: 0 }));
  const { workspace, generation: ownerGeneration, open } = state.owner;
  if (workspace !== owner.workspace || ownerGeneration !== owner.generation || open !== owner.open) {
    setState(generation(owner, target, state.focus));
  }

  const add = useCallback(() => {
    setState((current) => {
      if (current.instances.length >= MAX_TERMINALS) return current;
      const instance = createInstance(current.instances, targetRef.current);
      return { ...current, instances: [...current.instances, instance], active: instance.key, focus: { key: instance.key, tick: current.focus.tick + 1 } };
    });
  }, []);

  /** Shows a tab; the keyboard follows unless it stays in the tab list (arrow keys). */
  const select = useCallback((key: number, takeKeyboard: boolean) => {
    setState((current) => ({ ...current, active: key, focus: takeKeyboard ? { key, tick: current.focus.tick + 1 } : current.focus }));
  }, []);

  /** Drops a tab (its view closes the shell); closing the shown one shows its neighbour, the next one or
   *  else the one before, and the shown tab takes the keyboard. */
  const close = useCallback((key: number) => {
    setState((current) => {
      const index = current.instances.findIndex((instance) => instance.key === key);
      if (index < 0) return current;
      const instances = current.instances.filter((instance) => instance.key !== key);
      const active = current.active === key ? (instances[Math.min(index, instances.length - 1)]?.key ?? 0) : current.active;
      return { ...current, instances, active, focus: { key: active, tick: current.focus.tick + 1 } };
    });
  }, []);

  /** "New terminal": the shown tab's shell restarts in the IDE's checkout and takes the keyboard. */
  const restart = useCallback(() => {
    setState((current) => ({
      ...current,
      instances: current.instances.map((instance) =>
        instance.key === current.active ? { ...instance, ...targetRef.current, restart: instance.restart + 1, status: "starting", error: "" } : instance
      ),
      focus: { key: current.active, tick: current.focus.tick + 1 },
    }));
  }, []);

  const focusActive = useCallback(() => {
    setState((current) => ({ ...current, focus: { key: current.active, tick: current.focus.tick + 1 } }));
  }, []);

  /** A view reporting its shell; a tab already dropped (closed, or of an old generation) is ignored. */
  const update = useCallback((key: number, patch: TerminalUpdate) => {
    setState((current) =>
      current.instances.some((instance) => instance.key === key)
        ? { ...current, instances: current.instances.map((instance) => (instance.key === key ? { ...instance, ...patch } : instance)) }
        : current
    );
  }, []);

  return { instances: state.instances, active: state.active, focus: state.focus, add, select, close, restart, focusActive, update };
}
