/*
 * The selected debug session's call stack and variables (module-4-debug DESIGN §3.6). Read when the
 * session stops — threads, the stopped thread's frames, the top frame's scopes and the first scope's
 * variables — and on request after that. While the program runs the last stop's content stays, marked
 * as frozen: Core has already invalidated its references. A reference minted at an earlier stop comes
 * back `stale`; the stop is then read again once.
 */
import { useEffect, useRef, useState } from "react";
import { bridge } from "../../../lib/bridge";
import type { ProgramDebugFrame, ProgramDebugSession, ProgramDebugVariable, ProgramDebugView } from "../../../lib/program-debug-types";
import { errorMessage } from "./debug-copy";

/** Core's ceilings on one read: 20 stack frames, 100 variables. */
const FRAME_PAGE = 20;
const VARIABLE_PAGE = 100;

/** `more`: the last read filled a page, so the adapter may hold further children (Core reads ≤ 100 at a time). */
export type VariablePage = { items: ProgramDebugVariable[]; truncated: boolean; more: boolean };
export type VariableNode = VariablePage | { error: string } | "loading";
export type Inspection = {
  threads: { id: number; name: string }[];
  /** Frames read per thread; a thread not opened has none. */
  frames: Record<number, ProgramDebugFrame[]>;
  /** Whether a thread has more frames than read. */
  moreFrames: Record<number, boolean>;
  threadId: number;
  frameId?: number;
  scopes: { name: string; variablesReference: number }[];
  variables: Record<number, VariableNode>;
  expanded: number[];
  /** Content of an earlier stop (the program runs, or another stop is being read). */
  frozen: boolean;
  /** The stop was read again because a reference was stale. */
  reread: boolean;
  /** It was stale again: the program kept moving while being read. */
  unsettled: boolean;
  error: string;
  /** The session's stopEpoch this content was read at; undefined before the first read. */
  stop?: number;
  /** The thread the session stopped on: its top frame is the current line (DESIGN §3.10). */
  stoppedThread: number;
};

const EMPTY: Inspection = { threads: [], frames: {}, moreFrames: {}, threadId: 0, scopes: [], variables: {}, expanded: [], frozen: false, reread: false, unsettled: false, error: "", stoppedThread: 0 };

export function useDebugInspection(host: string, session: ProgramDebugSession | undefined) {
  const [view, setView] = useState<Inspection>(EMPTY);
  const [nonce, setNonce] = useState(0);
  const serial = useRef(0);
  const retried = useRef(false);
  const id = session?.id ?? "";
  const readable = Boolean(session && session.state === "stopped" && session.owner === "human");
  const control = session ? { sessionId: host, debugId: session.id, epoch: session.epoch } : undefined;
  const controlRef = useRef(control);
  controlRef.current = control;

  // Another session starts empty; one that runs again keeps its last stop, frozen.
  useEffect(() => {
    serial.current++;
    setView(EMPTY);
  }, [host, id]);

  useEffect(() => {
    if (!readable || !controlRef.current) {
      // A read still under way belongs to the stop that just ended: it must not land as current.
      serial.current++;
      setView((current) => (current.threads.length ? { ...current, frozen: true } : current));
      return;
    }
    const at = ++serial.current;
    const target = controlRef.current;
    const current = () => at === serial.current;
    const stop = session?.stopEpoch;
    setView((previous) => ({ ...previous, frozen: true, error: "" }));
    void (async () => {
      try {
        const threads = (await bridge.programDebugInspect(target, "threads", 0)).threads ?? [];
        const threadId = session?.threadId || threads[0]?.id || 0;
        const stack = await bridge.programDebugInspect(target, "stackTrace", threadId, 0, FRAME_PAGE);
        if (stack.stale) throw new StaleError();
        const frames = stack.stackFrames ?? [];
        const top = frames[0];
        const scopes = top ? await bridge.programDebugInspect(target, "scopes", top.id) : undefined;
        if (scopes?.stale) throw new StaleError();
        const first = scopes?.scopes?.[0];
        const variables = first ? await bridge.programDebugInspect(target, "variables", first.variablesReference, 0, VARIABLE_PAGE) : undefined;
        if (variables?.stale) throw new StaleError();
        if (!current()) return;
        setView({
          threads,
          frames: { [threadId]: frames },
          moreFrames: { [threadId]: frames.length === FRAME_PAGE },
          threadId,
          frameId: top?.id,
          scopes: scopes?.scopes ?? [],
          variables: first && variables ? { [first.variablesReference]: page(variables) } : {},
          expanded: first ? [first.variablesReference] : [],
          frozen: false,
          reread: retried.current,
          unsettled: false,
          error: "",
          stop,
          stoppedThread: threadId,
        });
        retried.current = false;
      } catch (cause) {
        if (!current()) return;
        if (cause instanceof StaleError && !retried.current) {
          retried.current = true;
          setNonce((value) => value + 1);
          return;
        }
        retried.current = false;
        setView((previous) => cause instanceof StaleError ? { ...previous, unsettled: true } : { ...previous, error: errorMessage(cause) });
      }
    })();
    // A new stop (stopEpoch), a new controller (epoch) or a request re-reads.
  }, [readable, id, session?.stopEpoch, session?.epoch, session?.threadId, nonce]);

  const read = async <T,>(run: () => Promise<T>, apply: (value: T) => void, failed?: (message: string) => void) => {
    const at = serial.current;
    try {
      const value = await run();
      if (at === serial.current) apply(value);
    } catch (cause) {
      if (at !== serial.current) return;
      if (failed) failed(errorMessage(cause));
      else setView((previous) => ({ ...previous, error: errorMessage(cause) }));
    }
  };

  // A reference the person's read found stale: the stop is read again and the view says so (DESIGN §3.6).
  const readStopAgain = () => {
    retried.current = true;
    setNonce((value) => value + 1);
  };

  const openFrame = (threadId: number, frameId: number) => {
    const target = controlRef.current;
    if (!readable || !target) return;
    void read(async () => {
      const scopes = await bridge.programDebugInspect(target, "scopes", frameId);
      const first = scopes.scopes?.[0];
      const variables = first && !scopes.stale ? await bridge.programDebugInspect(target, "variables", first.variablesReference, 0, VARIABLE_PAGE) : undefined;
      return { scopes, first, variables };
    }, ({ scopes, first, variables }) => {
      if (scopes.stale || variables?.stale) {
        readStopAgain();
        return;
      }
      setView((previous) => ({
        ...previous,
        threadId,
        frameId,
        scopes: scopes.scopes ?? [],
        variables: first && variables ? { [first.variablesReference]: page(variables) } : {},
        expanded: first ? [first.variablesReference] : [],
      }));
    });
  };

  const openThread = (threadId: number, more = false) => {
    const target = controlRef.current;
    if (!readable || !target) return;
    const start = more ? view.frames[threadId]?.length ?? 0 : 0;
    void read(() => bridge.programDebugInspect(target, "stackTrace", threadId, start, FRAME_PAGE), (stack) => {
      if (stack.stale) {
        readStopAgain();
        return;
      }
      const page = stack.stackFrames ?? [];
      setView((previous) => ({
        ...previous,
        frames: { ...previous.frames, [threadId]: more ? [...(previous.frames[threadId] ?? []), ...page] : page },
        moreFrames: { ...previous.moreFrames, [threadId]: page.length === FRAME_PAGE },
      }));
    });
  };

  const toggleVariable = (reference: number) => {
    const target = controlRef.current;
    if (view.expanded.includes(reference)) {
      setView((previous) => ({ ...previous, expanded: previous.expanded.filter((item) => item !== reference) }));
      return;
    }
    setView((previous) => ({ ...previous, expanded: [...previous.expanded, reference] }));
    if (view.variables[reference] || !readable || !target) return;
    setView((previous) => ({ ...previous, variables: { ...previous.variables, [reference]: "loading" } }));
    void read(() => bridge.programDebugInspect(target, "variables", reference, 0, VARIABLE_PAGE), (result) => {
      if (result.stale) {
        readStopAgain();
        return;
      }
      setView((previous) => ({ ...previous, variables: { ...previous.variables, [reference]: page(result) } }));
    }, (message) => setView((previous) => ({ ...previous, variables: { ...previous.variables, [reference]: { error: message } } })));
  };

  /** The next page of a variable's (or scope's) children, after the ones already read. */
  const moreVariables = (reference: number) => {
    const target = controlRef.current;
    const node = view.variables[reference];
    if (!readable || !target || !node || node === "loading" || "error" in node) return;
    const start = node.items.length;
    void read(() => bridge.programDebugInspect(target, "variables", reference, start, VARIABLE_PAGE), (result) => {
      if (result.stale) {
        readStopAgain();
        return;
      }
      setView((previous) => {
        const current = previous.variables[reference];
        if (!current || current === "loading" || "error" in current || current.items.length !== start) return previous;
        const next = page(result);
        return { ...previous, variables: { ...previous.variables, [reference]: { items: [...current.items, ...next.items], truncated: current.truncated || next.truncated, more: next.more } } };
      });
    });
  };

  return { view, readable, openFrame, openThread, toggleVariable, moreVariables, reload: () => setNonce((value) => value + 1) };
}

function page(result: ProgramDebugView): VariablePage {
  const items = result.variables ?? [];
  return { items, truncated: result.truncated, more: items.length === VARIABLE_PAGE };
}

class StaleError extends Error {}

export type DebugInspection = ReturnType<typeof useDebugInspection>;
