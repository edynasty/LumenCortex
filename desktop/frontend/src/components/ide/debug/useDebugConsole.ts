/*
 * The Debug Console's record and evaluation (module-4-debug DESIGN §3.12). Per debug session: Core's
 * `debug.*` events and the evaluations made here, in memory for the window. The events are heard at
 * window level, so the record grows while the console is closed or another conversation hosts Run and
 * Debug. Program output in daemon mode is read separately by the visible console from the Host.
 *
 * Evaluation follows Core (internal/debugger/manager.go Evaluate): without "Run code" Core runs nothing
 * in the program and only looks a variable up by name in the frame's visible scopes; with it the
 * adapter evaluates the expression, which needs the conversation's side-effect grant.
 */
import { useEffect, useRef, useState } from "react";
import { bridge, onRuntimeEvent } from "../../../lib/bridge";
import type { AppCopy } from "../../../lib/i18n/app-copy";
import { debugControlFor, debugControllerKey, debugStopEpoch } from "../../../lib/program-debug-types";
import type { ProgramDebugSession } from "../../../lib/program-debug-types";
import { coreErrorText, errorMessage } from "./debug-copy";
import { isGone } from "./debug-model";
import type { DebugInspection } from "./useDebugInspection";

/** Lines kept per debug session, and sessions kept per window (DESIGN §3.12). */
export const CONSOLE_LINES = 500;
export const CONSOLE_SESSIONS = 16;
/** Core's ceiling on an expression (bytes; a character is at least one). */
export const EXPRESSION_MAX = 1024;
const HISTORY = 100;
/** Core's read-only lookup takes only this (internal/debugger/manager.go `identifier`). */
const IDENTIFIER = /^[A-Za-z_$][A-Za-z0-9_$]*$/;

export type ConsoleEvent = "started" | "attached" | "stopped" | "continued" | "exited" | "terminated" | "lost" | "closed";
export type ConsoleEntry =
  | { kind: "event"; event: ConsoleEvent; reason?: string; threadId?: number; exitCode?: number; cleanupFailed?: boolean }
  | { kind: "input"; text: string; code: boolean }
  | { kind: "value"; text: string; omitted?: boolean }
  | { kind: "refused"; why: "readOnly" | "notFound" | "notGranted" | "startedBefore" | "stale"; name?: string }
  | { kind: "error"; text: string };
export type ConsoleLine = ConsoleEntry & { id: number; at: string };
export type ConsoleLogs = { order: string[]; lines: Record<string, ConsoleLine[]> };

const NO_LINES: ConsoleLine[] = [];
const EMPTY_LOGS: ConsoleLogs = { order: [], lines: {} };

const text = (value: unknown) => (typeof value === "string" ? value : undefined);
const number = (value: unknown) => (typeof value === "number" ? value : undefined);

/** One of Core's debug events as a console line; null for the ones the console does not record. */
export function eventEntry(type: string, data: Record<string, unknown> | undefined): ConsoleEntry | null {
  switch (type) {
    case "debug.session.started": return { kind: "event", event: "started" };
    case "debug.session.attached": return { kind: "event", event: "attached" };
    case "debug.stopped": return { kind: "event", event: "stopped", reason: text(data?.reason), threadId: number(data?.threadId) };
    case "debug.continued": return { kind: "event", event: "continued" };
    case "debug.exited": return { kind: "event", event: "exited", exitCode: number(data?.exitCode) };
    case "debug.terminated": return { kind: "event", event: "terminated" };
    case "debug.session.lost": return { kind: "event", event: "lost", reason: text(data?.reason) };
    case "debug.session.stopped": return { kind: "event", event: "closed", cleanupFailed: data?.cleanupFailed === true };
    default: return null;
  }
}

/** The record with a line added to a session's: its oldest line goes past 500, the least recent session past 16. */
export function appendLine(logs: ConsoleLogs, debugId: string, line: ConsoleLine): ConsoleLogs {
  const previous = logs.lines[debugId] ?? NO_LINES;
  const kept = previous.length >= CONSOLE_LINES ? previous.slice(previous.length - CONSOLE_LINES + 1) : previous;
  const order = [...logs.order.filter((id) => id !== debugId), debugId];
  const lines = { ...logs.lines, [debugId]: [...kept, line] };
  while (order.length > CONSOLE_SESSIONS) delete lines[order.shift() as string];
  return { order, lines };
}

type Input = {
  /** The conversation Run and Debug works in. */
  host: string;
  /** The debug session selected in Run and Debug: the console shows and evaluates in it. */
  session: ProgramDebugSession | undefined;
  inspection: DebugInspection;
  /** Whether this session may run code ("Run code"): the host allows it and the session started after. */
  codeGranted: boolean;
  /** Core refused code in a session while the conversation allows it: the session started before the grant. */
  onStartedBefore: (debugId: string) => void;
  labels: AppCopy;
};

/**
 * Why Core refused code (M4-L12): the conversation's grant read now says whether it was taken back or
 * the session kept the grant it started with (Core runtime/dap_debugger.go: a session's AllowEvaluate is
 * fixed at start). An unreadable grant is said as the missing grant.
 */
async function refusalOf(host: string): Promise<"notGranted" | "startedBefore"> {
  try {
    return (await bridge.programDebugState(host)).grant.allowEvaluate ? "startedBefore" : "notGranted";
  } catch {
    return "notGranted";
  }
}

export function useDebugConsole({ host, session, inspection, codeGranted, onStartedBefore, labels }: Input) {
  const [logs, setLogs] = useState<ConsoleLogs>(EMPTY_LOGS);
  const [codeOn, setCodeOn] = useState<Record<string, boolean>>({});
  const [evaluating, setEvaluating] = useState(false);
  const busy = useRef(false);
  const serial = useRef(0);
  const history = useRef<Record<string, string[]>>({});
  // The session and frame shown now. An answer lands after an await (a side-effect evaluation waits on
  // the adapter): by then the person may have selected another session or frame.
  const shown = useRef({ session, inspection });
  shown.current = { session, inspection };

  const add = (debugId: string, entry: ConsoleEntry, at = new Date().toISOString()) => {
    const line = { ...entry, id: ++serial.current, at } as ConsoleLine;
    setLogs((current) => appendLine(current, debugId, line));
  };

  useEffect(() => onRuntimeEvent((event) => {
    if (!event.type.startsWith("debug.")) return;
    const debugId = text(event.data?.debugId);
    const entry = debugId ? eventEntry(event.type, event.data) : null;
    if (debugId && entry) add(debugId, entry, event.at || undefined);
  }), []);

  const view = inspection.view;
  const blocked = !session ? labels.dcNoSession
    : isGone(session) ? labels.dcEnded
    : session.owner !== "human" ? labels.dcAgent
    : session.state !== "stopped" ? labels.dcRunning
    : view.frameId === undefined || view.frozen || view.stop !== debugStopEpoch(session) || (session.target && view.controller !== debugControllerKey(session)) ? labels.dcReading
    : "";
  const code = Boolean(session && codeGranted && codeOn[session.id]);

  return {
    lines: session ? logs.lines[session.id] ?? NO_LINES : NO_LINES,
    /** Why nothing can be evaluated now; "" when it can. */
    blocked,
    evaluating,
    /** "Run code": per session, off by default, only with the grant. */
    code,
    setCode: (on: boolean) => {
      if (session) setCodeOn((current) => ({ ...current, [session.id]: on }));
    },
    /** The session's earlier expressions, oldest first (↑ / ↓). */
    history: session ? history.current[session.id] ?? [] : [],
    clear: () => {
      if (!session) return;
      setLogs((current) => {
        if (!current.lines[session.id]) return current;
        const lines = { ...current.lines };
        delete lines[session.id];
        return { order: current.order.filter((id) => id !== session.id), lines };
      });
    },
    /** One at a time, in the frame selected in the call stack. */
    evaluate: async (expression: string) => {
      const asked = expression.trim();
      const frame = view.frameId;
      if (!asked || !session || blocked || busy.current || frame === undefined) return;
      const debugId = session.id;
      const earlier = (history.current[debugId] ?? []).filter((item) => item !== asked);
      history.current[debugId] = [...earlier, asked].slice(-HISTORY);
      add(debugId, { kind: "input", text: asked, code });
      busy.current = true;
      setEvaluating(true);
      try {
        const result = await bridge.programDebugEvaluate(debugControlFor(host, session), frame, asked, code);
        if (result.notGranted) {
          const why = await refusalOf(host);
          add(debugId, { kind: "refused", why });
          if (why === "startedBefore") onStartedBefore(debugId);
        } else if (result.stale) {
          add(debugId, { kind: "refused", why: "stale" });
          // Only the session asked in: another one shown meanwhile has its own stop and reads it itself.
          if (!session.target && shown.current.session?.id === debugId) shown.current.inspection.reload();
        } else {
          add(debugId, { kind: "value", text: result.value, ...(result.omitted ? { omitted: true } : {}) });
          // Code ran in the program: what the selected frame shows may have changed. Re-read the frame
          // selected now in the same session and stop (DESIGN §3.12 "keeps the selected frame"), never
          // the frame asked in once the person has moved on, and nothing in another session.
          const now = shown.current;
          const current = now.inspection.view;
          if (code && !session.target && now.session?.id === debugId && current.frameId !== undefined && !current.frozen && current.stop === now.session.stopEpoch) {
            now.inspection.openFrame(current.threadId, current.frameId);
          }
        }
      } catch (cause) {
        const message = errorMessage(cause);
        // Core says "denied" both for a non-name in read-only mode and for a control it refuses; only
        // the first is the read-only rule.
        if (!code && !IDENTIFIER.test(asked) && message.includes("debug operation denied")) add(debugId, { kind: "refused", why: "readOnly" });
        else if (!code && message.includes("not in bounded visible scopes")) add(debugId, { kind: "refused", why: "notFound", name: asked });
        else add(debugId, { kind: "error", text: coreErrorText(cause, labels) });
      } finally {
        busy.current = false;
        setEvaluating(false);
      }
    },
  };
}

export type DebugConsole = ReturnType<typeof useDebugConsole>;
