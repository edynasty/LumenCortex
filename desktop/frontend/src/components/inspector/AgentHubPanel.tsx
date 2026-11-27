import { useCallback, useEffect, useRef, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { bridge } from "../../lib/bridge";
import type {
  HubCommand,
  HubCommandArgs,
  HubCommandOutcome,
  HubEventGap,
  HubEventNotice,
  HubTaskSpec,
  HubVerb,
  HubView,
  WorkerMessage,
} from "../../lib/hub-types";
import type { RuntimeEvent } from "../../types";
import { Button } from "../primitives/Button";
import { HubAgentFacts, HubAgentList } from "./AgentHubAgents";
import type { SteerRow } from "./AgentHubActions";
import { HubAgentControls, HubHandoff, HubLeases, HubOutput, HubSteer } from "./AgentHubActions";
import { HubMessages, HubPlan, HubTasks } from "./AgentHubTasks";
import { useHubStream } from "./useHubStream";
import "./agent-hub.css";

const MAX_OUTPUT = 40;
const MAX_STEERS = 20;
const MAX_MESSAGES = 200;
const REFRESH_DELAY_MS = 150;

// The event families that change what the view shows: a run's lifecycle and tools, the agent tree, its
// tasks, leases, jobs, debug sessions and kernels, and the commands and messages that act on them.
// Output and model deltas only extend the output channel.
const VIEW_EVENTS = ["agent.", "hub.command.", "run.", "session.", "tool.", "subagent.", "task.", "task_state.",
  "worker.", "job.", "debug.", "eval."];

function changesView(type: string): boolean {
  if (type.endsWith(".output") || type === "llm.delta") return false;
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
 * The Agent Hub: one Core HubView rendered as an agent tree plus per-agent controls, and every action a
 * Hub command carrying the revision the view was read at. Core owns the state; the panel keeps only what
 * the user typed, the last projection it read and the events its stream delivered.
 */
export function AgentHubPanel({ sessionId, labels, onSelect, onOpenSession }: {
  sessionId: string; labels: AppCopy; onSelect: (id: string) => void; onOpenSession: (id: string) => void;
}) {
  const [view, setView] = useState<HubView>();
  const [selected, setSelected] = useState(sessionId);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [revision, setRevision] = useState(0);
  const [gap, setGap] = useState<HubEventGap>();
  const [resumed, setResumed] = useState(false);
  const [output, setOutput] = useState<RuntimeEvent[]>([]);
  const [steers, setSteers] = useState<SteerRow[]>([]);
  const [steerDraft, setSteerDraft] = useState("");
  const [handoffTarget, setHandoffTarget] = useState("");
  const [handoffAgent, setHandoffAgent] = useState("");
  const [handoffNote, setHandoffNote] = useState("");
  const [messages, setMessages] = useState<WorkerMessage[]>([]);
  const [recipient, setRecipient] = useState("");
  const [body, setBody] = useState("");
  const [plan, setPlan] = useState<Array<HubTaskSpec & { dependencies: string }>>([{ id: "task-1", goal: "", dependencies: "" }]);

  const mounted = useRef(true);
  const messageID = useRef(crypto.randomUUID());
  // The steer text of a command id, so an applied event (which carries no body) can name what it applied.
  const steerTexts = useRef(new Map<string, string>());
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
    let refresh = false;
    for (const event of next.events) {
      if (event.type === "agent.steer.queued" || event.type === "agent.steer.applied") {
        const commandId = typeof event.data?.commandId === "string" ? event.data.commandId : "";
        const status: SteerRow["status"] = event.type === "agent.steer.applied" ? "applied" : "queued";
        if (commandId) {
          const text = steerTexts.current.get(commandId) ?? "";
          setSteers(rows => {
            const known = rows.find(row => row.commandId === commandId);
            if (known) return rows.map(row => row.commandId === commandId && status === "applied" ? { ...row, status } : row);
            return [...rows, { commandId, text, status }].slice(-MAX_STEERS);
          });
        }
        refresh = true;
        continue;
      }
      if (event.type.endsWith(".output") || event.type === "llm.delta") {
        setOutput(rows => [...rows, event].slice(-MAX_OUTPUT));
      }
      if (changesView(event.type)) refresh = true;
    }
    if (refresh) scheduleRefresh();
  }, [scheduleRefresh]);

  // Live stream: Core's events with a cursor, and the gap it reports when its buffer dropped deliveries.
  // The backend already re-read the durable range a gap named; the panel only reports that it happened.
  const stream = useHubStream(sessionId, labels.hubStreamOff, {
    onNotice: applyNotice,
    onEnd: scheduleRefresh,
    onError: cause => setError(`${labels.hubStreamUnavailable}: ${String(cause)}`),
  });
  const { live: streamLive, end: streamEnd, viewRead } = stream;

  useEffect(() => {
    let disposed = false;
    let reading = false;
    let failed = false;
    const read = async () => {
      if (reading || failed) return;
      reading = true;
      try {
        const next = await bridge.hubView(sessionId);
        if (!disposed) {
          setView(next);
          setError("");
          setSelected(current => next.agents.some(agent => agent.sessionId === current) ? current : next.root);
          viewRead(next.cursor);
        }
      } catch (cause) {
        failed = true;
        if (!disposed) setError(`${labels.runtimeUnavailable}: ${String(cause)}`);
      } finally {
        reading = false;
      }
    };
    void read();
    // Events drive the refresh while the stream is up; without it the pane polls.
    const timer = window.setInterval(() => { if (!streamLive) void read(); }, 3000);
    return () => { disposed = true; window.clearInterval(timer); };
  }, [sessionId, revision, streamLive, viewRead, labels.runtimeUnavailable]);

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
          const page = await bridge.workerMessages(sessionId, cursor);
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
  }, [sessionId, revision, labels.runtimeUnavailable]);

  const applyOutcome = useCallback((outcome: HubCommandOutcome) => {
    if (outcome.agent?.sessionId) {
      const agent = outcome.agent;
      setView(current => current && { ...current, agents: current.agents.map(row => row.sessionId === agent.sessionId ? agent : row) });
    }
    if (outcome.status === "rejected") {
      setNotice(refusalText(outcome, labels));
      // A stale command means the projection moved on: read it again so the next action carries the
      // live revision instead of asking the user to press refresh.
      if (outcome.code === "stale_revision") scheduleRefresh();
      return;
    }
    // Core ran the command (or is still running it) but has no recorded outcome to return: the view is
    // the record of what it did, so read it rather than let the user send the command again.
    if (outcome.code === "pending" || outcome.code === "unrecorded") {
      setNotice(outcome.code === "pending" ? labels.hubCommandPending : labels.hubCommandUnrecorded);
      scheduleRefresh();
      return;
    }
    setNotice(outcome.status === "duplicate" ? labels.hubCommandDuplicate : outcome.note ?? "");
  }, [labels, scheduleRefresh]);

  const run = useCallback(async (verb: HubVerb, args?: HubCommandArgs, agentId = selected): Promise<HubCommandOutcome | undefined> => {
    const agent = view?.agents.find(row => row.sessionId === agentId);
    if (!agent || busy) return undefined;
    setBusy(true);
    const command: HubCommand = {
      sessionId: agent.sessionId,
      runId: agent.runId,
      commandId: crypto.randomUUID(),
      expectedRevision: agent.revision,
      verb,
      args,
    };
    try {
      const outcome = await bridge.controlHub(command);
      if (mounted.current) applyOutcome(outcome);
      return outcome;
    } catch (cause) {
      if (mounted.current) setError(String(cause));
      return undefined;
    } finally {
      if (mounted.current) setBusy(false);
    }
  }, [view, selected, busy, applyOutcome]);

  // An action outside the command plane (a worker message, a task DAG, a proposed task, a subtree
  // cancel) changes the projection without an outcome to apply: read the view again.
  const act = async (operation: () => Promise<unknown>) => {
    if (busy) return;
    setBusy(true);
    try {
      await operation();
      if (mounted.current) { setError(""); setNotice(""); scheduleRefresh(); }
    } catch (cause) {
      if (mounted.current) setError(String(cause));
    } finally {
      if (mounted.current) setBusy(false);
    }
  };

  const sendSteer = async () => {
    const text = steerDraft.trim();
    const agent = view?.agents.find(row => row.sessionId === selected);
    if (!text || !agent || busy) return;
    const commandId = crypto.randomUUID();
    steerTexts.current.set(commandId, text);
    setBusy(true);
    try {
      const outcome = await bridge.controlHub({
        sessionId: agent.sessionId, runId: agent.runId, commandId,
        expectedRevision: agent.revision, verb: "steer", args: { text },
      });
      if (!mounted.current) return;
      applyOutcome(outcome);
      if (outcome.status !== "rejected") {
        setSteers(rows => [...rows, { commandId, text, status: "queued" as const }].slice(-MAX_STEERS));
        setSteerDraft("");
      }
    } catch (cause) {
      if (mounted.current) setError(String(cause));
    } finally {
      if (mounted.current) setBusy(false);
    }
  };

  const sendHandoff = async () => {
    const outcome = await run("handoff", {
      target: handoffTarget || undefined,
      agent: handoffAgent.trim() || undefined,
      note: handoffNote.trim() || undefined,
    });
    if (outcome && outcome.status !== "rejected") {
      setNotice(labels.hubHandoffDone.replace("{target}", outcome.target || handoffTarget || selected));
      setHandoffNote("");
    }
  };

  const agent = view?.agents.find(row => row.sessionId === selected);
  const leases = view?.leases ?? [];

  return <section className="ri-hub" aria-label={labels.hubTitle}>
    <header className="ri-debug-actions">
      <h3>{labels.hubTitle}</h3>
      <span className={"hub-stream " + (streamLive ? "live" : "off")} role="status">{streamLive ? labels.hubLive : labels.hubStreamOff}</span>
      <Button size="sm" disabled={busy} onClick={() => setRevision(value => value + 1)}>{labels.runtimeRefresh}</Button>
    </header>
    <p>{labels.hubHint}</p>
    {streamEnd && !streamLive && <p className="hub-gap" role="status">{labels.hubStreamClosed}: {streamEnd}</p>}
    {gap && <p className="hub-gap" role="status">{labels.hubStreamGap.replace("{lost}", String(gap.lost))}{resumed ? ` ${labels.hubStreamResumed}` : ""}</p>}
    {notice && <p className="hub-notice" role="status">{notice}</p>}
    {error && <p role="alert" className="ri-error">{error}</p>}
    {!view && !error && <p role="status">{labels.runtimeLoading}</p>}

    {view && <HubAgentList agents={view.agents} selected={selected} labels={labels} onSelect={setSelected} />}
    {view && !agent && view.agents.length > 0 && <p>{labels.hubSelectAgent}</p>}
    {agent && <section className="hub-detail" aria-label={labels.runtimeDetails}>
      <HubAgentFacts agent={agent} labels={labels} />
      <HubAgentControls agent={agent} busy={busy} labels={labels} onCommand={verb => void run(verb)} />
      <HubSteer draft={steerDraft} rows={steers} busy={busy} labels={labels} onDraft={setSteerDraft} onSend={() => void sendSteer()} />
      <HubHandoff agents={view?.agents ?? []} selected={selected} target={handoffTarget} agent={handoffAgent} note={handoffNote}
        busy={busy} labels={labels} onTarget={setHandoffTarget} onAgent={setHandoffAgent} onNote={setHandoffNote} onSend={() => void sendHandoff()} />
      <HubLeases leases={leases} labels={labels} />
      <HubOutput events={output} labels={labels} />
    </section>}

    {view && !view.tasks.length && <HubPlan plan={plan} busy={busy} labels={labels} onPlan={setPlan}
      onConfigure={rows => void act(() => bridge.configureHub(sessionId, rows))} />}
    {!!view?.tasks.length && <HubTasks tasks={view.tasks} agents={view.agents} busy={busy} disabled={Boolean(error)} labels={labels}
      onStart={taskId => void act(() => bridge.startProposedTask(sessionId, taskId))}
      onSelectWorker={id => { onSelect(id); setSelected(id); setRecipient(id); }}
      onOpenSession={onOpenSession}
      onCancelWorker={id => void act(() => bridge.cancelSubtree(id))} />}
    <HubMessages root={sessionId} messages={messages} agents={view?.agents ?? []} recipient={recipient} body={body} busy={busy} labels={labels}
      onRecipient={value => { setRecipient(value); messageID.current = crypto.randomUUID(); }}
      onBody={value => { setBody(value); messageID.current = crypto.randomUUID(); }}
      onSend={() => void act(async () => {
        await bridge.sendWorkerMessage(sessionId, recipient, messageID.current, body);
        if (mounted.current) { setBody(""); messageID.current = crypto.randomUUID(); }
      })} />
  </section>;
}