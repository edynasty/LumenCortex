/*
 * Reads what the thread's status signals show (DT-02a). Checks and the Hub view's spend are read once
 * when the thread opens and again when a run of it ends or a check changes; the live tool and usage come
 * from the window's runtime events. It never starts a Hub stream: the window holds the only one
 * (app_hub.go), and this view must not take it over.
 *
 * A read that fails leaves its signal out rather than showing a guess; the Inspector's pages carry the
 * full state and its errors.
 */
import { useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { HubView } from "../../lib/hub-types";
import { checkTally, currentTool, usageFromEvents, usageFromHub, type CheckTally, type CurrentTool, type RunUsage } from "../../lib/thread-signals";
import type { ChecksInfo, RuntimeEvent } from "../../types";
import { changesChecks } from "../inspector/useChecks";

export type ThreadSignals = {
  tool?: CurrentTool;
  checks?: CheckTally;
  usage?: RunUsage;
};

export function useThreadSignals(sessionId: string, running: boolean, events: readonly RuntimeEvent[]): ThreadSignals {
  const [checks, setChecks] = useState<ChecksInfo>();
  const [hub, setHub] = useState<HubView>();
  const [reads, setReads] = useState(0);
  const seen = useRef(-1);

  // A different thread starts without signals; a refusal also clears the domain it could not read.
  useEffect(() => {
    setChecks(undefined);
    setHub(undefined);
  }, [sessionId]);

  useEffect(() => {
    if (!sessionId) return;
    let current = true;
    bridge.sessionChecks(sessionId).then((info) => { if (current) setChecks(info); }, () => { if (current) setChecks(undefined); });
    bridge.hubView(sessionId).then((view) => { if (current) setHub(view); }, () => { if (current) setHub(undefined); });
    return () => { current = false; };
  }, [sessionId, reads]);

  // Events already in the window when the thread opens were read with it; only newer ones refresh.
  useEffect(() => {
    seen.current = events.at(-1)?.seq ?? -1;
    // Only on a new thread: the event effect below moves the mark afterwards.
  }, [sessionId]);

  // A run that ended has its final spend and may have changed its checks.
  const wasRunning = useRef(running);
  useEffect(() => {
    if (wasRunning.current && !running) setReads((count) => count + 1);
    wasRunning.current = running;
  }, [running]);

  useEffect(() => {
    let refresh = false;
    for (const event of events) {
      if (event.seq <= seen.current) continue;
      if (event.sessionId === sessionId && event.type !== "run.stopped" && changesChecks(event)) refresh = true;
    }
    if (events.length) seen.current = Math.max(seen.current, events[events.length - 1].seq);
    if (refresh) setReads((count) => count + 1);
  }, [events, sessionId]);

  return useMemo(() => ({
    tool: running ? currentTool(events, sessionId) : undefined,
    checks: checkTally(checks),
    usage: usageFromEvents(events, sessionId) ?? usageFromHub(hub, sessionId),
  }), [running, events, sessionId, checks, hub]);
}
