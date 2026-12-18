import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { EvalKernelInspection } from "../../lib/eval-kernel-types";
import type { KernelRow } from "./notebook-kernels";

/** The most names one read asks Core for: a bounded list, the same bound as the kernel console. */
export const KERNEL_VARIABLES_LIMIT = 100;

/** The kernel a variables read belongs to: its page session, language, id and generation. */
export type KernelVariablesTarget = {
  sessionId: string;
  language: string;
  kernelId: string;
  generation: number;
};

export type KernelVariablesState =
  | { phase: "closed" }
  | { phase: "loading"; target: KernelVariablesTarget }
  | { phase: "ready"; target: KernelVariablesTarget; inspection: EvalKernelInspection }
  | { phase: "error"; target: KernelVariablesTarget; error: string };

const CLOSED: KernelVariablesState = { phase: "closed" };

/**
 * The read-only variables view of one notebook kernel. Every read is owned: it carries a ticket, and
 * closing, reopening, a session switch or the row's kernel changing (another id, a new generation, no
 * longer live) takes a new one, so a late answer for one kernel is dropped instead of shown under
 * another. It only inspects; it never executes code.
 */
export function useKernelVariables(sessionId: string, rows: KernelRow[]) {
  const [state, setState] = useState<KernelVariablesState>(CLOSED);
  const ticket = useRef(0);
  // The kernel each language has right now, for a read that settles between a render and its effects.
  const latest = useRef({ sessionId, rows });
  latest.current = { sessionId, rows };

  const close = useCallback(() => {
    ticket.current += 1;
    setState(CLOSED);
  }, []);

  const read = useCallback((target: KernelVariablesTarget) => {
    const mine = ++ticket.current;
    setState({ phase: "loading", target });
    const owned = () => ticket.current === mine && current(latest.current.sessionId, latest.current.rows, target);
    bridge.inspectEvalKernel(target.sessionId, target.kernelId, [], KERNEL_VARIABLES_LIMIT).then(
      (inspection) => { if (owned()) setState({ phase: "ready", target, inspection }); },
      (err: unknown) => { if (owned()) setState({ phase: "error", target, error: err instanceof Error ? err.message : String(err) }); },
    );
  }, []);

  const target = state.phase === "closed" ? null : state.target;

  /** Open the view for a row's kernel, or close it when it already shows that kernel. */
  const toggle = useCallback((row: KernelRow) => {
    if (target?.language === row.language) {
      close();
      return;
    }
    read({ sessionId, language: row.language, kernelId: row.kernelId, generation: row.generation });
  }, [close, read, sessionId, target?.language]);

  const refresh = useCallback(() => {
    if (target) read(target);
  }, [read, target]);

  // The kernel the view shows is gone or replaced: what it listed belongs to another kernel.
  useEffect(() => {
    if (target && !current(sessionId, rows, target)) close();
  }, [close, rows, sessionId, target]);

  // A read still in flight when the page unmounts lands nowhere.
  useEffect(() => () => { ticket.current += 1; }, []);

  return { state, openLanguage: target?.language ?? "", toggle, refresh, close };
}

/** Whether target is still the live, current kernel of its language on this session's page. */
function current(sessionId: string, rows: KernelRow[], target: KernelVariablesTarget): boolean {
  if (target.sessionId !== sessionId) return false;
  const row = rows.find((entry) => entry.language === target.language);
  return !!row && row.alive && row.kernelId === target.kernelId && row.generation === target.generation;
}
