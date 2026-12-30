import { useCallback, useContext, useEffect, useRef, useState, type RefObject } from "react";
import type { Terminal } from "@xterm/xterm";
import { HarnessTerminalContext, type LoginRequest } from "./harness-login";
import { bridge } from "../../lib/bridge";
import type { StartTerminal, TerminalCheckout } from "./types";

/** Desktop shows at most this many terminal tabs. */
export const MAX_TERMINALS = 8;

export type TerminalStatus = "starting" | "running" | "exited" | "failed";

/** One terminal tab: its shell is started, written to and closed by its TerminalView. */
export type TerminalInstance = {
  /** The tab's identity for React, focus and status updates; never a pty id. */
  key: number;
  /** The smallest number no other open tab has when it was added: its label, stable while it lives. */
  ordinal: number;
  /** Local display commands target this tab's xterm, never its pty or another tab. */
  view: { current: Terminal | null };
  /** Where its shell started; a shell never changes directory. */
  checkout: TerminalCheckout;
  start: StartTerminal;
  login?: LoginRequest;
  /** Bumped by "New terminal": the shell is replaced in place, in the IDE's checkout of the moment. */
  restart: number;
  status: TerminalStatus;
  exitCode: number;
  error: string;
  /** The exact Host terminal id currently assigned to the tab. */
  managedId?: string;
  managedGeneration?: number;
};

/** What a view reports about its shell. */
export type TerminalUpdate = Partial<Pick<TerminalInstance, "status" | "exitCode" | "error" | "managedId">>;

export type ExistingTerminal = { id: string; checkout: TerminalCheckout };

/** The instance that should take the keyboard; a new `tick` asks again. `guarded`: asked from outside the
 *  panel (it opened), so the view checks `mayTakeFocus` right before it takes the keyboard. */
export type TerminalFocus = { key: number; tick: number; guarded?: boolean };

/** Where focus was when the panel was last asked to take the keyboard, and whether a press outside the
 *  panel has voided that request since. */
export type TerminalFocusGuard = { current: { origin: Element | null; voided: boolean } };

/** Kept by the panel's owner, in the eager chunk: re-read after each request's commit (a closing menu has
 *  handed focus back to its button by then); any press outside `container` voids it until the next one. */
export function useTerminalFocusGuard(request: number, container: RefObject<HTMLElement | null>): TerminalFocusGuard {
  const guard = useRef<TerminalFocusGuard["current"]>({ origin: null, voided: false });
  useEffect(() => {
    guard.current = { origin: document.activeElement, voided: false };
  }, [request]);
  useEffect(() => {
    const onPointerDown = (event: Event) => {
      if (!(event.target instanceof Node && container.current?.contains(event.target))) guard.current.voided = true;
    };
    document.addEventListener("pointerdown", onPointerDown, true);
    return () => document.removeEventListener("pointerdown", onPointerDown, true);
  }, [container]);
  return guard;
}

/** Read at the moment a view would take the keyboard: a guarded request goes ahead only while focus is
 *  where it was asked from, nowhere, or already in this terminal, and never after a press elsewhere. */
export function mayTakeFocus(focus: TerminalFocus, guard: TerminalFocusGuard | undefined, host: HTMLElement | null) {
  if (!focus.guarded || !guard) return true;
  const { origin, voided } = guard.current;
  if (voided) return false;
  const now = document.activeElement;
  return now === null || now === document.body || now === origin || Boolean(host?.contains(now));
}

type Target = { checkout: TerminalCheckout; start: StartTerminal; login?: LoginRequest };
/** What the terminals belong to: a change of any part is a new generation. */
export type TerminalOwner = { workspace: string; generation?: number; open: boolean; managed?: readonly ExistingTerminal[] };
type State = { owner: TerminalOwner; instances: TerminalInstance[]; active: number; focus: TerminalFocus };

let lastKey = 0;

function createInstance(instances: TerminalInstance[], target: Target, managedGeneration?: number): TerminalInstance {
  let ordinal = 1;
  while (instances.some((instance) => instance.ordinal === ordinal)) ordinal += 1;
  lastKey += 1;
  return { key: lastKey, ordinal, view: { current: null }, ...target, managedGeneration, restart: 0, status: "starting", exitCode: 0, error: "" };
}

/** A workspace's terminals: one shell once a workspace is open; the focus request is carried over, so a
 *  shell started by a workspace switch does not take the keyboard. */
function generation(owner: TerminalOwner, target: Target, focus: TerminalFocus): State {
  const instances: TerminalInstance[] = [];
  if (owner.open) {
    const daemonGeneration = owner.managed ? (owner.generation ?? 0) : undefined;
    for (const terminal of owner.managed?.slice(0, MAX_TERMINALS) ?? []) {
      instances.push({ ...createInstance(instances, { ...target, checkout: terminal.checkout }, daemonGeneration), managedId: terminal.id });
    }
    if (!instances.length) instances.push(createInstance([], target, daemonGeneration));
  }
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
  const terminal = useContext(HarnessTerminalContext);
  const request = terminal?.request;
  // A newly opened, empty panel can use its first shell. A restored shell must never receive input.
  const initial = useRef(owner.open && !owner.managed?.length ? request : undefined);
  const [state, setState] = useState(() => generation(owner, { ...target, login: initial.current }, { key: 0, tick: 0 }));
  const { workspace, generation: ownerGeneration, open, managed } = state.owner;
  if (workspace !== owner.workspace || ownerGeneration !== owner.generation || open !== owner.open || managed !== owner.managed) {
    setState(generation(owner, target, state.focus));
  }

  const addShell = useCallback((login?: LoginRequest) => {
    setState((current) => {
      if (current.instances.length >= MAX_TERMINALS) return current;
      const instance = createInstance(current.instances, { ...targetRef.current, login }, current.owner.managed ? (current.owner.generation ?? 0) : undefined);
      return { ...current, instances: [...current.instances, instance], active: instance.key, focus: { key: instance.key, tick: current.focus.tick + 1 } };
    });
  }, []);

  const add = useCallback(() => addShell(), [addShell]);
  const handled = useRef<typeof request>();
  useEffect(() => {
    if (!terminal || !request || request === handled.current || !owner.open) return;
    handled.current = request;
    const full = state.instances.length >= MAX_TERMINALS;
    if (request !== initial.current && !full) addShell(request);
    terminal.consume(request, full && request !== initial.current);
  }, [request, owner.open, terminal, state.instances.length, addShell]);

  /** Shows a tab; the keyboard follows unless it stays in the tab list (arrow keys). */
  const select = useCallback((key: number, takeKeyboard: boolean) => {
    setState((current) => ({ ...current, active: key, focus: takeKeyboard ? { key, tick: current.focus.tick + 1 } : current.focus }));
  }, []);

  /** Drops a tab (its view closes the shell); closing the shown one shows its neighbour, the next one or
   *  else the one before, and the shown tab takes the keyboard. */
  const remove = useCallback((key: number, takeKeyboard = true) => {
    setState((current) => {
      const index = current.instances.findIndex((instance) => instance.key === key);
      if (index < 0) return current;
      const instances = current.instances.filter((instance) => instance.key !== key);
      const active = current.active === key ? (instances[Math.min(index, instances.length - 1)]?.key ?? 0) : current.active;
      return { ...current, instances, active, focus: takeKeyboard ? { key: active, tick: current.focus.tick + 1 } : current.focus };
    });
  }, []);

  /** "New terminal": the shown tab's shell restarts in the IDE's checkout and takes the keyboard. */
  const restart = useCallback(() => {
    setState((current) => ({
      ...current,
      instances: current.instances.map((instance) =>
        instance.key === current.active ? { ...instance, ...targetRef.current, login: undefined, restart: instance.restart + 1, status: "starting", error: "" } : instance
      ),
      focus: { key: current.active, tick: current.focus.tick + 1 },
    }));
  }, []);

  const focusActive = useCallback((guarded = false) => {
    setState((current) => ({ ...current, focus: { key: current.active, tick: current.focus.tick + 1, guarded } }));
  }, []);

  /** A view reporting its shell; a tab already dropped (closed, or of an old generation) is ignored. */
  const update = useCallback((key: number, patch: TerminalUpdate) => {
    setState((current) =>
      current.instances.some((instance) => instance.key === key)
        ? { ...current, instances: current.instances.map((instance) => (instance.key === key ? { ...instance, ...patch } : instance)) }
        : current
    );
  }, []);

  const closing = useRef(new Set<number>());
  const close = (key: number) => {
    const instance = state.instances.find((tab) => tab.key === key);
    if (managed && instance?.status === "starting") return;
    if (!managed || !instance?.managedId || instance.status === "exited") {
      remove(key);
      return;
    }
    if (closing.current.has(key)) return;
    closing.current.add(key);
    void bridge.terminalClose(instance.managedId).then(() => {
      // A slow close may finish after the user has started typing in another control.
      const active = document.activeElement;
      remove(key, active === document.body || Boolean(active?.closest(".terminal-pane")));
    }, (reason: unknown) => {
      update(key, { error: String(reason) });
    }).finally(() => closing.current.delete(key));
  };

  return { instances: state.instances, active: state.active, focus: state.focus, add, select, close, restart, focusActive, update };
}
