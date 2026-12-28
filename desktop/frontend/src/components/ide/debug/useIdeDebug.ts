/*
 * The IDE's program debugging, held once for the window (module-4-debug DESIGN §3): the open project's
 * debugger configuration, the conversation it hangs under, Core's debug sessions, the selected one's
 * stack and variables, the checkout's breakpoints, the paused line and the Debug Console. Run and
 * Debug, the editors' gutters, the debug toolbar, the console and the keys (F5, F9, F10, F11, ⇧F5,
 * ⇧F11) all read and drive this one copy, so a key or a breakpoint works without the side bar open.
 *
 * Reads: the configuration the first time the IDE comes to the front for the project, setting and
 * open (a later mode switch reads nothing); the sessions as useProgramDebug reads them, never polled.
 */
import { useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../../lib/bridge";
import { isExternal } from "../../../app/hooks/useHarness";
import { useDiscoveryChanges, useProjectOpens } from "../../../lib/debug-discovery";
import type { AppCopy } from "../../../lib/i18n/app-copy";
import { debugCheckoutKey, MAX_CHECKOUT_BREAKPOINTS, MAX_FILE_BREAKPOINTS, toggleBreakpoint, useBreakpoints } from "../../../lib/program-breakpoints";
import { debugControllerKey, debugStopEpoch } from "../../../lib/program-debug-types";
import type { ProgramDebugHost } from "../../../lib/program-debug-types";
import { sessionRuntime } from "../../../lib/session-runtime";
import { sessionUI } from "../../../lib/session-ui";
import type { Session } from "../../../types";
import type { Checkout } from "../../../workbench/store/types";
import { fill } from "../../../lib/i18n/fill";
import type { BreakpointMark, DebugMarks, FrameMark } from "../code/engine";
import { breakpointStatus, debugHost, framePath, isBroken, isGone, MAX_DEBUG_SESSIONS, splitArgs } from "./debug-model";
import { coreErrorText } from "./debug-copy";
import { lastLaunch } from "./launch-memory";
import { useDebugConsole } from "./useDebugConsole";
import { useDebugInspection } from "./useDebugInspection";
import { useProgramDebug, type DebugCommand } from "./useProgramDebug";

type Input = {
  workspace: string;
  checkout: Checkout;
  /** The Agent panel's conversation in front ("" = a new one). */
  chatActive: string;
  sessions: readonly Session[];
  /** The IDE is in front: the configuration is read when it comes forward. */
  inFront: boolean;
  labels: AppCopy;
  /** Opens a checkout file at a line as a preview, without bringing the IDE forward (DESIGN §3.10). */
  onShowFrame: (path: string, line: number) => void;
  /** Brings Run and Debug forward with the keyboard in it: F5 with nothing it can start on its own. */
  onShowView: () => void;
  /** The window's error toast: a breakpoint the ceiling turned away. */
  onError: (message: string) => void;
};

/** A paused frame's line in the checkout (DESIGN §3.10). */
export type PausedLine = { path: string; line: number; kind: FrameMark["kind"] };

const NO_FRAMES: readonly PausedLine[] = [];

export function useIdeDebug({ workspace, checkout, chatActive, sessions, inFront, labels, onShowFrame, onShowView, onError }: Input) {
  const discover = useDiscoveryChanges();
  const opens = useProjectOpens();
  // The configuration belongs to the project it was read for; another project's never shows.
  const [read, setRead] = useState<{ workspace: string; config?: ProgramDebugHost; error?: string } | null>(null);
  const [configNonce, setConfigNonce] = useState(0);
  // The session the Stop dialog was asked for ("id:epoch"): the dialog is that session's alone.
  const [stopAsked, setStopAsked] = useState("");

  // Read when the IDE first comes to the front for this project, setting and open, and on Retry; a
  // mode switch after that asks Core nothing (module-1 mode rule). An answer lands only while it is
  // still the latest asked, even if the IDE has gone to the back meanwhile.
  const key = `${workspace}\n${discover}\n${opens}\n${configNonce}`;
  const asked = useRef("");
  useEffect(() => {
    if (!inFront || !workspace || asked.current === key) return;
    asked.current = key;
    const land = (next: { config?: ProgramDebugHost; error?: string }) => { if (asked.current === key) setRead({ workspace, ...next }); };
    bridge.programDebugHost().then(
      (config) => land({ config }),
      (cause) => land({ error: coreErrorText(cause, labels) }),
    );
  }, [inFront, workspace, key, labels]);

  const mine = read?.workspace === workspace ? read : null;
  const config = mine?.config ?? null;
  const configError = mine?.error ?? "";

  const panelSession = sessions.find((session) => session.id === chatActive);
  const candidate = debugHost(checkout, chatActive, panelSession ? sessionRuntime(panelSession, workspace).kind : "");
  const host = candidate.kind === "session" && isExternal(sessions.find((row) => row.id === candidate.sessionId))
    ? { kind: "none" as const, reason: "external" as const } : candidate;
  const hostId = host.kind === "session" && config?.source ? host.sessionId : "";
  const hostSession = host.kind === "session" ? sessions.find((session) => session.id === host.sessionId) : undefined;
  const hostTitle = hostSession ? sessionUI(hostSession).title : host.kind === "session" ? host.sessionId.slice(0, 8) : "";
  const storageKey = debugCheckoutKey(workspace, checkout.key);
  const debug = useProgramDebug({ host: hostId, opened: opens, root: storageKey, labels });
  const inspection = useDebugInspection(hostId, debug.selected);
  const breakpoints = useBreakpoints(storageKey);
  const debugConsole = useDebugConsole({
    host: hostId, session: debug.selected, inspection, labels,
    codeGranted: Boolean(debug.selected && debug.runsCode(debug.selected)),
    onStartedBefore: debug.startedBeforeEvaluate,
  });

  const session = debug.selected;
  const view = inspection.view;
  const live = Boolean(session && !isGone(session));
  const controlled = Boolean(session && live && session.owner === "human");
  const stopFor = controlled && session ? debugControllerKey(session) : "";
  const stopOpen = stopAsked !== "" && stopAsked === stopFor;
  // The session it was asked for ended, changed hands or is no longer the selected one: the question
  // is dropped, so it never comes back by itself for another session (D42b-IR-F01).
  useEffect(() => {
    if (stopAsked && !stopOpen) setStopAsked("");
  }, [stopAsked, stopOpen]);

  // The paused line shows while a stop you control has been read; while a command is on its way, the
  // program is (about to be) moving, so the marker goes rather than pointing at where it was.
  const reading = !session || session.state !== "stopped" || session.owner !== "human" || debug.busy || view.frozen || view.stop !== debugStopEpoch(session) || (session.target && view.controller !== debugControllerKey(session));
  const stopKey = !reading && session ? `${session.target ? debugControllerKey(session) : session.id}:${debugStopEpoch(session)}` : "";
  const paused = useMemo<readonly PausedLine[]>(() => {
    if (!stopKey) return NO_FRAMES;
    const lines: PausedLine[] = [];
    const top = view.frames[view.stoppedThread]?.[0];
    const topPath = framePath(top?.source);
    if (top && topPath) lines.push({ path: topPath, line: top.line, kind: "top" });
    if (view.frameId !== undefined && view.frameId !== top?.id) {
      const frame = view.frames[view.threadId]?.find((item) => item.id === view.frameId);
      const path = framePath(frame?.source);
      if (frame && path) lines.push({ path, line: frame.line, kind: "selected" });
    }
    return lines;
  }, [stopKey, view]);
  const frameKey = stopKey ? `${stopKey}:${view.threadId}:${view.frameId ?? ""}` : "";

  // A new stop opens the top frame's file at its line, once; a frame outside the checkout opens nothing.
  const showFrame = useRef(onShowFrame);
  showFrame.current = onShowFrame;
  const opened = useRef("");
  const top = paused.find((line) => line.kind === "top");
  useEffect(() => {
    if (!stopKey || opened.current === stopKey) return;
    opened.current = stopKey;
    if (top) showFrame.current(top.path, top.line);
  }, [stopKey, top]);

  // Per file, the marks its editor's gutter shows; the same object while nothing in it changes.
  const verification = live ? debug.verification : undefined;
  const marks = useMemo(() => {
    const cache = new Map<string, DebugMarks>();
    return (path: string): DebugMarks => {
      const cached = cache.get(path);
      if (cached) return cached;
      const answers = verification?.[path];
      const points: BreakpointMark[] = (breakpoints[path] ?? []).map((point) => {
        const status = breakpointStatus(point, answers);
        const hover = status.state === "disabled" ? labels.rdBpDisabled
          : status.state === "unverified" ? status.message || labels.rdBpUnverified
          : status.boundLine ? fill(labels.rdBpBound, { line: status.boundLine })
          : "";
        return { line: point.line, state: status.state, hover };
      });
      const frames = paused.filter((line) => line.path === path).map(({ line, kind }) => ({ line, kind }));
      const next = { breakpoints: points, frames };
      cache.set(path, next);
      return next;
    };
  }, [breakpoints, verification, paused, labels]);

  const canStep = controlled && session?.state === "stopped";

  return {
    config,
    configError,
    reloadConfig: () => setConfigNonce((value) => value + 1),
    host,
    hostId,
    hostTitle,
    storageKey,
    /** Core's debug sessions under the host and the actions on them. */
    program: debug,
    inspection,
    /** The Debug Console: the selected session's record and evaluation (DESIGN §3.12). */
    console: debugConsole,
    breakpoints,
    /** Lines the debugger is paused on, in checkout files. */
    paused,
    /** Changes with every stop read and frame picked: the editor brings the line into view once per key. */
    frameKey,
    marks,
    /**
     * F5 (DESIGN §3.11): continue a paused session you control; with none live, start the last
     * launch of this checkout; when that cannot start by itself, show Run and Debug. False when the
     * key does nothing (the program runs, or the Agent controls it).
     */
    start: (): boolean => {
      if (session && live) {
        if (!canStep) return false;
        void debug.command("continue");
        return true;
      }
      const form = lastLaunch(storageKey);
      const adapter = config?.adapters.find((item) => item.id === form.adapter && item.available);
      const args = splitArgs(form.args);
      const program = form.program.trim();
      if (!hostId || !debug.state?.grant.enabled || !adapter || !program || !args || debug.live >= MAX_DEBUG_SESSIONS) {
        onShowView();
        return true;
      }
      void debug.launch({ adapterId: adapter.id, program, args });
      return true;
    },
    /** F10, F11, ⇧F11: only while a session you control is paused. */
    step: (action: Extract<DebugCommand, "step_over" | "step_into" | "step_out">): boolean => {
      if (!canStep) return false;
      void debug.command(action);
      return true;
    },
    /** ⇧F5 and the toolbar's Stop: asks first (DESIGN §3.7). */
    askStop: (): boolean => {
      if (!controlled || !session || isBroken(session)) return false;
      setStopAsked(stopFor);
      return true;
    },
    stopAsked: stopOpen,
    cancelStop: () => setStopAsked(""),
    stop: (terminate: boolean) => {
      setStopAsked("");
      void debug.stopSession(terminate);
    },
    /** F9 and the gutter: a breakpoint on the line of a checkout file, added or removed. */
    toggleBreakpointAt: (path: string, line: number) => {
      if (!storageKey || toggleBreakpoint(storageKey, path, line)) return;
      onError(fill(labels.rdBpLimit, { file: MAX_FILE_BREAKPOINTS, total: MAX_CHECKOUT_BREAKPOINTS }));
    },
  };
}

export type IdeDebug = ReturnType<typeof useIdeDebug>;
