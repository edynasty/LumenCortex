/*
 * The host conversation's program debugging (module-4-debug DESIGN §3.3–§3.8): Core's grant and debug
 * sessions, read when the host changes, after every action and — coalesced — on the host's `debug.*`
 * events, never polled. Actions go one at a time. Every advancing command waits briefly for the stop
 * Core reports (ControlAndWait); a longer wait would hold Core's per-session lock and block Pause.
 */
import { useEffect, useMemo, useRef, useState } from "react";
import { bridge, onRuntimeEvent } from "../../../lib/bridge";
import type { AppCopy } from "../../../lib/i18n/app-copy";
import { checkoutBreakpoints, enabledLines, saveExceptionFilters, savedExceptionFilters, useBreakpoints } from "../../../lib/program-breakpoints";
import type { ProgramDebugControl, ProgramDebugGrant, ProgramDebugSession, ProgramDebugState, ProgramDebugStop, ProgramDebugStopInfo } from "../../../lib/program-debug-types";
import { cleanupText, coreErrorText, errorMessage } from "./debug-copy";
import { fill } from "../../timeline/timeline-copy";
import { isGone } from "./debug-model";

/** Seconds an advancing command waits for its stop (DESIGN §3.5); after that the events take over. */
const ADVANCE_WAIT = 2;
const PAUSE_WAIT = 5;
const EVENT_COALESCE_MS = 100;

/** One breakpoint as the adapter answered it, against the line asked for. */
export type BreakpointAnswer = { asked: number; line: number; verified: boolean; message?: string };
/** Per checkout-relative path: the adapter's answers, or the error that sending the file met. */
export type Verification = Record<string, BreakpointAnswer[] | { error: string }>;
export type DebugNotice = { tone: "info" | "error"; text: string };
export type DebugCommand = "continue" | "pause" | "step_over" | "step_into" | "step_out";
export type LaunchRequest = { adapterId: string; program: string; args: string[] };
const NO_SESSIONS: ProgramDebugSession[] = [];

function chooseSession(current: string, sessions: readonly ProgramDebugSession[]): string {
  if (sessions.some((session) => session.id === current)) return current;
  return (sessions.find((session) => !isGone(session)) ?? sessions[0])?.id ?? "";
}

const byStart = (a: ProgramDebugSession, b: ProgramDebugSession) => a.startedAt.localeCompare(b.startedAt);

function answers(asked: number[], result: { breakpoints: { line: number; verified: boolean; message?: string }[] }): BreakpointAnswer[] {
  return asked.map((line, index) => {
    const answer = result.breakpoints[index];
    return answer
      ? { asked: line, line: answer.line || line, verified: answer.verified, ...(answer.message ? { message: answer.message } : {}) }
      : { asked: line, line, verified: false };
  });
}

/**
 * `opened` counts the project's opens (lib/debug-discovery useProjectOpens): opening the project again,
 * the same folder too, replaces Core's engine, whose grants and debug sessions live only in it
 * (Core runtime/dap_debugger.go initDebug), so the host is read afresh as if it had changed.
 */
export function useProgramDebug({ host, opened, root, labels }: { host: string; opened: number; root: string; labels: AppCopy }) {
  const scope = `${opened}:${host}`;
  // The state with the host it was read for: in the render right after a host change the hook still
  // holds the previous host's answer, and its sessions must not meet the new host's id or checkout.
  const [loaded, setLoaded] = useState<{ scope: string; state: ProgramDebugState }>();
  const state = loaded?.scope === scope ? loaded.state : undefined;
  const [loadError, setLoadError] = useState("");
  const [selectedId, setSelectedId] = useState("");
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<DebugNotice | null>(null);
  const [stops, setStops] = useState<Record<string, ProgramDebugStopInfo>>({});
  const [exits, setExits] = useState<Record<string, number>>({});
  const [verification, setVerification] = useState<Record<string, Verification>>({});
  // The program each session this window launched runs: Core's snapshot names only the adapter.
  const [programs, setPrograms] = useState<Record<string, string>>({});
  const [nonce, setNonce] = useState(0);
  const generation = useRef(0);
  const working = useRef(false);
  // What each session this window launched was last given, per file ("4,9"): the sessions whose
  // breakpoints follow the saved ones. An Agent's session keeps the Agent's.
  const sent = useRef<Record<string, Record<string, string>>>({});
  const saved = useBreakpoints(root);
  // Sessions whose adapter died (DESIGN §3.8). Core closes and unlists such a session right after
  // `debug.session.lost` (internal/debugger/manager.go events → stopSession), so the row the person was
  // looking at is kept here, read-only, with Core's reason, until the host changes or the project reopens.
  const [lost, setLost] = useState<Record<string, ProgramDebugSession>>({});
  const lostRef = useRef<Record<string, ProgramDebugSession>>({});
  const listedRef = useRef<readonly ProgramDebugSession[]>(NO_SESSIONS);

  useEffect(() => {
    generation.current++;
    setLoaded(undefined);
    setLoadError("");
    setSelectedId("");
    setNotice(null);
    lostRef.current = {};
    listedRef.current = NO_SESSIONS;
    setLost({});
  }, [scope]);

  useEffect(() => {
    if (!host) return;
    let disposed = false;
    bridge.programDebugState(host).then(
      (next) => {
        if (disposed) return;
        listedRef.current = next.sessions ?? NO_SESSIONS;
        setLoaded({ scope, state: next });
        setLoadError("");
        setSelectedId((current) => chooseSession(current, [...listedRef.current, ...Object.values(lostRef.current)]));
      },
      (cause) => { if (!disposed) setLoadError(errorMessage(cause)); },
    );
    return () => { disposed = true; };
  }, [scope, nonce]);

  useEffect(() => {
    if (!host) return;
    let timer = 0;
    const off = onRuntimeEvent((event) => {
      if (event.sessionId !== host || !event.type.startsWith("debug.")) return;
      const debugId = typeof event.data?.debugId === "string" ? event.data.debugId : "";
      const exitCode = event.data?.exitCode;
      if (event.type === "debug.exited" && debugId && typeof exitCode === "number") setExits((current) => ({ ...current, [debugId]: exitCode }));
      const last = event.type === "debug.session.lost" ? listedRef.current.find((session) => session.id === debugId) : undefined;
      if (last) {
        const reason = typeof event.data?.reason === "string" ? event.data.reason : "";
        lostRef.current = { ...lostRef.current, [last.id]: { ...last, state: "lost", error: last.error || reason } };
        setLost(lostRef.current);
      }
      if (!timer) timer = window.setTimeout(() => { timer = 0; setNonce((value) => value + 1); }, EVENT_COALESCE_MS);
    });
    return () => { off(); window.clearTimeout(timer); };
  }, [host]);

  const listed = state?.sessions ?? NO_SESSIONS;
  const sessions = useMemo(() => {
    const kept = Object.values(lost).filter((row) => !listed.some((session) => session.id === row.id));
    return kept.length ? [...listed, ...kept].sort(byStart) : listed;
  }, [listed, lost]);
  const selected = sessions.find((session) => session.id === selectedId);

  // A change to the saved breakpoints reaches every live session this window launched, file by file.
  useEffect(() => {
    for (const session of sessions) {
      const last = sent.current[session.id];
      if (!last || session.owner !== "human" || isGone(session)) continue;
      for (const path of new Set([...Object.keys(saved), ...Object.keys(last)])) {
        const lines = enabledLines(saved[path]);
        const key = lines.join(",");
        if ((last[path] ?? "") === key) continue;
        last[path] = key;
        const control = { sessionId: host, debugId: session.id, epoch: session.epoch };
        bridge.programDebugBreakpoints(control, path, lines.map((line) => ({ line }))).then(
          (result) => setVerification((current) => ({ ...current, [session.id]: { ...current[session.id], [path]: answers(lines, result) } })),
          (cause) => setVerification((current) => ({ ...current, [session.id]: { ...current[session.id], [path]: { error: coreErrorText(cause, labels) } } })),
        );
      }
    }
  }, [saved, sessions, host, labels]);

  // `current` is false once the host has changed: Core's answer still lands in the per-session records,
  // but never selects a session or speaks in the new host's view.
  const act = async (run: (current: () => boolean) => Promise<void>) => {
    if (working.current || !host) return;
    working.current = true;
    const at = generation.current;
    const current = () => at === generation.current;
    setBusy(true);
    setNotice(null);
    try {
      await run(current);
    } catch (cause) {
      if (current()) setNotice({ tone: "error", text: coreErrorText(cause, labels) });
    } finally {
      working.current = false;
      setBusy(false);
      if (current()) setNonce((value) => value + 1);
    }
  };

  const record = (result: ProgramDebugStop, current: () => boolean) => {
    if (current()) setSelectedId(result.session.id);
    if (result.stop.reason !== "timeout" && result.stop.reason !== "pending") {
      setStops((current) => ({ ...current, [result.session.id]: result.stop }));
    }
  };

  const control = (session: ProgramDebugSession): ProgramDebugControl => ({ sessionId: host, debugId: session.id, epoch: session.epoch });

  return {
    state,
    loadError,
    sessions,
    /** Sessions Core still holds (closed aside): they count towards its limit and end with a grant change. */
    live: listed.filter((session) => session.state !== "closed").length,
    selected,
    select: setSelectedId,
    busy,
    notice,
    dismissNotice: () => setNotice(null),
    /** The StopInfo of the selected session's current stop, when a wait observed it. */
    stop: selected && stops[selected.id]?.stopEpoch === selected.stopEpoch ? stops[selected.id] : undefined,
    exitCode: selected ? exits[selected.id] : undefined,
    verification: selected ? verification[selected.id] : undefined,
    programs,
    reload: () => setNonce((value) => value + 1),
    grant: (next: ProgramDebugGrant) => act(() => bridge.programDebugGrant(host, next)),
    /**
     * Start, send the saved breakpoints file by file (a failing file does not stop the launch) and the
     * debugger's remembered exception filters the adapter declared, configure.
     */
    launch: (request: LaunchRequest) => act(async (current) => {
      const snapshot = await bridge.programDebugStart({ sessionId: host, ...request, prepareForAttach: false });
      if (current()) setSelectedId(snapshot.id);
      setPrograms((current) => ({ ...current, [snapshot.id]: request.program }));
      const target = { sessionId: host, debugId: snapshot.id, epoch: snapshot.epoch };
      const given: Record<string, string> = {};
      const results: Verification = {};
      for (const [path, points] of Object.entries(checkoutBreakpoints(root))) {
        const lines = enabledLines(points);
        if (!lines.length) continue;
        given[path] = lines.join(",");
        try {
          results[path] = answers(lines, await bridge.programDebugBreakpoints(target, path, lines.map((line) => ({ line }))));
        } catch (cause) {
          results[path] = { error: coreErrorText(cause, labels) };
        }
      }
      sent.current[snapshot.id] = given;
      setVerification((current) => ({ ...current, [snapshot.id]: results }));
      const supported = snapshot.exceptionFilters ?? [];
      const filters = savedExceptionFilters(request.adapterId).filter((id) => supported.includes(id));
      let filterProblem = "";
      if (filters.length) {
        try {
          await bridge.programDebugExceptionFilters(target, filters);
        } catch (cause) {
          filterProblem = coreErrorText(cause, labels);
        }
      }
      record(await bridge.programDebugControlWait({ ...target, action: "configure" }, ADVANCE_WAIT, false, false), current);
      if (filterProblem && current()) setNotice({ tone: "error", text: fill(labels.rdFiltersFailed, { reason: filterProblem }) });
    }),
    command: (action: DebugCommand) => {
      const session = selected;
      if (!session) return Promise.resolve();
      const wait = action === "pause" ? PAUSE_WAIT : ADVANCE_WAIT;
      return act(async (current) => record(await bridge.programDebugControlWait({ ...control(session), action, threadId: session.threadId }, wait, false, false), current));
    },
    /**
     * The exception filters ticked for the selected session's debugger: remembered for the next launch,
     * and sent now when the session is live and yours.
     */
    exceptionFilters: (filters: string[]) => {
      const session = selected;
      if (!session) return Promise.resolve();
      saveExceptionFilters(session.adapterId, filters);
      if (session.owner !== "human" || isGone(session)) return Promise.resolve();
      return act(async () => { await bridge.programDebugExceptionFilters(control(session), filters); });
    },
    /** "human" takes control from the Agent; "agent" hands it back (Core Transfer, AC-D-08). */
    transfer: (owner: "human" | "agent") => {
      const session = selected;
      if (!session) return Promise.resolve();
      return act(async () => { await bridge.programDebugTakeover(control(session), owner); });
    },
    stopSession: (terminate: boolean) => {
      const session = selected;
      if (!session) return Promise.resolve();
      return act(async (current) => {
        const result = await bridge.programDebugStop(control(session), terminate);
        if (current()) setNotice({ tone: "info", text: cleanupText(result.cleanup, terminate, labels) });
      });
    },
  };
}

export type ProgramDebug = ReturnType<typeof useProgramDebug>;
