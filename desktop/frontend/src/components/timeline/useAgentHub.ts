import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type {
  HubCommandArgs,
  HubCommandOutcome,
  HubEventGap,
  HubEventNotice,
  HubTaskSpec,
  HubVerb,
  HubView,
  WorkerMessage,
} from "../../lib/hub-types";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { HostEvent } from "../../types";
import { isOutputEvent } from "./timeline-model";
import { useHubStream } from "./useHubStream";

const MAX_OUTPUT = 40;
const MAX_STEERS = 20;
const MAX_MESSAGES = 200;
const REFRESH_DELAY_MS = 150;
/** While the stream is live the view is still read every this many 3s ticks (30s). */
const LIVE_RECONCILE_TICKS = 10;

export type SteerRow = { commandId: string; sessionId: string; text: string; status: "queued" | "applied" };

// The event families whose live hints change what the view shows: a run's lifecycle and tools, the agent
// tree, its tasks, leases, jobs, debug sessions and kernels, and the commands and messages that act on
// them. Output and model deltas only extend the output channel. A durable event the stream applied is
// always followed by a re-read (applyNotice), whatever its family.
const VIEW_EVENTS = ["agent.", "hub.command.", "run.", "session.", "tool.", "subagent.", "task.", "task_state.",
  "worker.", "job.", "debug.", "eval."];

function changesView(type: string): boolean {
  if (isOutputEvent(type)) return false;
  return VIEW_EVENTS.some(prefix => type.startsWith(prefix));
}

function refusalText(outcome: HubCommandOutcome, labels: AppCopy): string {
  switch (outcome.code) {
    case "stale_revision": return labels.hubCommandStale;
    case "run_inactive": return labels.hubCommandInactive;
    case "run_held": return labels.hubCommandHeld;
    case "worktree_owned": return labels.hubCommandWorktreeOwned;
    case "invalid": return labels.hubCommandInvalid;
    case "duplicate": return labels.hubCommandDuplicate;
    default: return outcome.error || labels.hubCommandRejected;
  }
}

/**
 * The Agent Hub of one root session (module-2-agents DESIGN §14.7–§14.8): Core's HubView, the live
 * stream that keeps it current, and every action as a Hub command carrying the revision the view was
 * read at. Core owns the state; the hook keeps only the last projection it read, the events its stream
 * delivered and the steers this window sent. What the person types stays in the components.
 */
export function useAgentHub(rootSessionId: string, labels: AppCopy) {
  const [view, setView] = useState<HubView>();
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [revision, setRevision] = useState(0);
  const [gap, setGap] = useState<HubEventGap>();
  const [resumed, setResumed] = useState(false);
  const [output, setOutput] = useState<HostEvent[]>([]);
  const [steers, setSteers] = useState<SteerRow[]>([]);
  const [messages, setMessages] = useState<WorkerMessage[]>([]);

  const mounted = useRef(true);
  // The steer of a command id, so an applied event (which carries no body) can name what it applied.
  const steerTexts = useRef(new Map<string, { text: string; sessionId: string }>());
  const refreshTimer = useRef<number>();
  const refreshPending = useRef(false);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; window.clearTimeout(refreshTimer.current); };
  }, []);

  const scheduleRefresh = useCallback(() => {
    if (refreshPending.current) return;
    refreshPending.current = true;
    refreshTimer.current = window.setTimeout(() => {
      refreshPending.current = false;
      setRevision(value => value + 1);
    }, REFRESH_DELAY_MS);
  }, []);

  const applyNotice = useCallback((next: HubEventNotice) => {
    if (next.gap) {
      setGap(next.gap);
      setResumed(Boolean(next.repaired));
    }
    // The opening notice and an event the stream handled by re-reading both ask for Core's view.
    let refresh = Boolean(next.opened || next.refresh);
    for (const event of next.events) {
      if (event.type === "agent.steer.queued" || event.type === "agent.steer.applied") {
        const commandId = typeof event.data?.commandId === "string" ? event.data.commandId : "";
        const status: SteerRow["status"] = event.type === "agent.steer.applied" ? "applied" : "queued";
        if (commandId) {
          const sent = steerTexts.current.get(commandId);
          setSteers(rows => {
            const known = rows.find(row => row.commandId === commandId);
            if (known) return rows.map(row => row.commandId === commandId && status === "applied" ? { ...row, status } : row);
            return [...rows, { commandId, sessionId: sent?.sessionId ?? event.sessionId ?? "", text: sent?.text ?? "", status }].slice(-MAX_STEERS);
          });
        }
        refresh = true;
        continue;
      }
      if (isOutputEvent(event.type)) {
        setOutput(rows => [...rows, event].slice(-MAX_OUTPUT));
        continue;
      }
      // The backend passes on a durable event only because this panel re-reads Core's view for it
      // (desktopKnowsEvent, exact reviewed types): including ones the panel has no handling of its own for.
      if (event.reliability !== "live" || changesView(event.type)) refresh = true;
    }
    if (refresh) scheduleRefresh();
  }, [scheduleRefresh]);

  // Live stream through the Host: applied events in history order, live output, and the gap it reports
  // when deliveries were lost. The backend already read the history a gap missed; the view only reports
  // that it happened.
  const stream = useHubStream(rootSessionId, labels.hubStreamOff, {
    onNotice: applyNotice,
    onMissed: scheduleRefresh,
    onEnd: scheduleRefresh,
    onError: cause => setError(`${labels.hubStreamUnavailable}: ${String(cause)}`),
  });
  const { live: streamLive, beginRead, viewRead } = stream;

  useEffect(() => {
    let disposed = false;
    let reading = false;
    let failed = false;
    const read = async () => {
      if (reading || failed) return;
      reading = true;
      // What this read covers is fixed before it begins: only notices taken earlier are in Core's view.
      const token = beginRead();
      try {
        const next = await bridge.hubView(rootSessionId);
        if (!disposed) {
          setView(next);
          setError("");
          viewRead(token);
        }
      } catch (cause) {
        failed = true;
        if (!disposed) setError(`${labels.runtimeUnavailable}: ${String(cause)}`);
      } finally {
        reading = false;
      }
    };
    void read();
    // Events drive the refresh while the stream is up; without it the view polls. A live stream is still
    // reconciled now and then: a Wails delivery has no acknowledgement, and the last notice of a quiet
    // stream that never arrived leaves no later number to show the hole.
    let ticks = 0;
    const timer = window.setInterval(() => { ticks += 1; if (!streamLive || ticks % LIVE_RECONCILE_TICKS === 0) void read(); }, 3000);
    return () => { disposed = true; window.clearInterval(timer); };
  }, [rootSessionId, revision, streamLive, beginRead, viewRead, labels.runtimeUnavailable]);

  useEffect(() => {
    let disposed = false;
    let reading = false;
    let failed = false;
    let cursor = 0;
    setMessages([]);
    const read = async () => {
      if (reading || failed) return;
      reading = true;
      try {
        let recent: WorkerMessage[] = [];
        for (;;) {
          const page = await bridge.workerMessages(rootSessionId, cursor);
          if (disposed) return;
          recent = [...recent, ...page.messages].slice(-MAX_MESSAGES);
          if (!page.hasMore) break;
          if (page.cursor <= cursor) throw new Error(labels.runtimeUnavailable);
          cursor = page.cursor;
        }
        if (!disposed) setMessages(recent);
      } catch (cause) {
        failed = true;
        if (!disposed) setError(`${labels.runtimeUnavailable}: ${String(cause)}`);
      } finally {
        reading = false;
      }
    };
    void read();
    const timer = window.setInterval(() => { void read(); }, 2000);
    return () => { disposed = true; window.clearInterval(timer); };
  }, [rootSessionId, revision, labels.runtimeUnavailable]);

  const applyOutcome = useCallback((outcome: HubCommandOutcome) => {
    if (outcome.agent?.sessionId) {
      const agent = outcome.agent;
      setView(current => current && { ...current, agents: current.agents.map(row => row.sessionId === agent.sessionId ? agent : row) });
    }
    if (outcome.status === "rejected") {
      setNotice(refusalText(outcome, labels));
      // A stale command means the projection moved on: read it again so the next action carries the
      // live revision instead of asking the person to press refresh.
      if (outcome.code === "stale_revision") scheduleRefresh();
      return;
    }
    // Core ran the command (or is still running it) but has no recorded outcome to return: the view is
    // the record of what it did, so read it rather than let the person send the command again.
    if (outcome.code === "pending" || outcome.code === "unrecorded") {
      setNotice(outcome.code === "pending" ? labels.hubCommandPending : labels.hubCommandUnrecorded);
      scheduleRefresh();
      return;
    }
    setNotice(outcome.status === "duplicate" ? labels.hubCommandDuplicate : outcome.note ?? "");
  }, [labels, scheduleRefresh]);

  const command = useCallback(async (agentId: string, verb: HubVerb, args?: HubCommandArgs, commandId = crypto.randomUUID()): Promise<HubCommandOutcome | undefined> => {
    const agent = view?.agents.find(row => row.sessionId === agentId);
    if (!agent || busy) return undefined;
    setBusy(true);
    try {
      const outcome = await bridge.controlHub({ sessionId: agent.sessionId, runId: agent.runId, commandId, expectedRevision: agent.revision, verb, args });
      if (mounted.current) applyOutcome(outcome);
      return outcome;
    } catch (cause) {
      if (mounted.current) setError(String(cause));
      return undefined;
    } finally {
      if (mounted.current) setBusy(false);
    }
  }, [view, busy, applyOutcome]);

  /** A steer; true when Core took it (queued, duplicate, or ran without a recorded outcome). */
  const steer = useCallback(async (agentId: string, text: string): Promise<boolean> => {
    const commandId = crypto.randomUUID();
    steerTexts.current.set(commandId, { text, sessionId: agentId });
    const outcome = await command(agentId, "steer", { text }, commandId);
    if (!outcome || outcome.status === "rejected") return false;
    if (mounted.current) setSteers(rows => rows.some(row => row.commandId === commandId) ? rows : [...rows, { commandId, sessionId: agentId, text, status: "queued" as const }].slice(-MAX_STEERS));
    return true;
  }, [command]);

  const handoff = useCallback(async (agentId: string, args: { target?: string; agent?: string; note?: string }): Promise<boolean> => {
    const outcome = await command(agentId, "handoff", args);
    if (!outcome || outcome.status === "rejected") return false;
    if (mounted.current) setNotice(labels.hubHandoffDone.replace("{target}", outcome.target || args.target || agentId));
    return true;
  }, [command, labels]);

  // An action outside the command plane (a worker message, a task DAG, a proposed task, a subtree
  // cancel) changes the projection without an outcome to apply: read the view again.
  const act = useCallback(async (operation: () => Promise<unknown>): Promise<boolean> => {
    if (busy) return false;
    setBusy(true);
    try {
      await operation();
      if (mounted.current) { setError(""); setNotice(""); scheduleRefresh(); }
      return true;
    } catch (cause) {
      if (mounted.current) setError(String(cause));
      return false;
    } finally {
      if (mounted.current) setBusy(false);
    }
  }, [busy, scheduleRefresh]);

  return {
    view, error, notice, busy, gap, resumed, output, steers, messages,
    streamLive, streamEnd: stream.end,
    refresh: () => setRevision(value => value + 1),
    command,
    steer,
    handoff,
    configure: (rows: HubTaskSpec[]) => act(() => bridge.configureHub(rootSessionId, rows)),
    startTask: (taskId: string) => act(() => bridge.startProposedTask(rootSessionId, taskId)),
    cancelWorker: (sessionId: string) => act(() => bridge.cancelSubtree(sessionId)),
    sendMessage: (recipient: string, messageId: string, body: string) => act(() => bridge.sendWorkerMessage(rootSessionId, recipient, messageId, body)),
  };
}

export type AgentHub = ReturnType<typeof useAgentHub>;
