/*
 * The Agents of this project held at a boundary (module-4-debug DESIGN §3.13), so Run and Debug shows
 * both debuggers. Each run in progress is read as a Hub view; a pause or a resume anywhere reads them
 * again. Core carries the boundary and the reason; nothing here controls a run.
 */
import { useEffect, useRef, useState } from "react";
import { bridge, onRuntimeEvent } from "../../../lib/bridge";
import type { HubAgent } from "../../../lib/hub-types";

export type PausedAgent = {
  /** The conversation the run belongs to: its timeline shows the whole tree. */
  root: string;
  sessionId: string;
  /** The catalog agent, for a sub-agent that has no conversation title of its own. */
  agent?: string;
  boundary: string;
  step?: number;
  tool?: string;
  /** Core's reason for this run's pause; absent when the recorded pause is an earlier run's. */
  reason?: string;
};

/** At most this many runs are read on each pause or resume. */
export const MAX_PAUSED_ROOTS = 16;
/** A burst of pauses and resumes (a step) is read once. */
const SETTLE_MS = 150;

/**
 * The live agents of one Hub view that are held at a boundary. The conversation a held agent belongs to
 * is the top of its branch in this view, so a sub-agent read from its parent's tree names the parent's
 * conversation rather than itself (DESIGN §3.13).
 */
export function pausedOf(root: string, agents: readonly HubAgent[]): PausedAgent[] {
  const parents = new Map(agents.map((agent) => [agent.sessionId, agent.parentSessionId ?? ""]));
  const conversation = (sessionId: string) => {
    let top = sessionId;
    // The walk is bounded and cycle-safe: a malformed relation cannot loop here.
    for (let step = 0; step < 32; step++) {
      const parent = parents.get(top);
      if (!parent || parent === top) break;
      top = parent;
    }
    // A branch whose top is not this view's root lost its parent in the projection: it still belongs
    // to the conversation the view was read for.
    return top === sessionId && sessionId !== root ? root : top;
  };
  return agents
    .filter((agent) => agent.live && agent.state === "paused")
    .map((agent) => {
      // Everything the row says about the stop must be this run's: the durable pause row outlives the
      // run that recorded it (Core clears it on resume or at the run's end, but a view can be read
      // between the two), so an earlier run's row contributes nothing.
      const recorded = agent.paused && agent.paused.runId === agent.runId ? agent.paused : undefined;
      return {
        root: conversation(agent.sessionId),
        sessionId: agent.sessionId,
        agent: agent.agent,
        boundary: agent.boundary?.event || recorded?.boundary || "",
        step: agent.boundary?.step ?? recorded?.step,
        tool: agent.boundary?.tool,
        reason: recorded?.reason,
      };
    });
}

export function usePausedAgents(activeRunIds: ReadonlySet<string>): PausedAgent[] {
  const [agents, setAgents] = useState<PausedAgent[]>([]);
  const roots = [...activeRunIds].sort().slice(0, MAX_PAUSED_ROOTS);
  const key = roots.join("\n");
  const generation = useRef(0);
  const readRef = useRef<() => void>(() => undefined);

  readRef.current = () => {
    const mine = ++generation.current;
    if (roots.length === 0) {
      setAgents((current) => (current.length === 0 ? current : []));
      return;
    }
    // A run that ended between the list and the read has no view; the others still count.
    void Promise.allSettled(roots.map((root) => bridge.hubView(root))).then((results) => {
      if (mine !== generation.current) return;
      // A sub-agent's own run is also in its parent's tree: list it once. The entry that knows where
      // it sits (its branch names a parent) wins over the one read from the agent's own run, where it
      // is that view's root and so knows no conversation.
      const held = new Map<string, PausedAgent>();
      const order: string[] = [];
      results.forEach((result, index) => {
        if (result.status !== "fulfilled") return;
        for (const agent of pausedOf(roots[index], result.value.agents ?? [])) {
          const known = held.get(agent.sessionId);
          if (!known) {
            held.set(agent.sessionId, agent);
            order.push(agent.sessionId);
          } else if (known.root === known.sessionId && agent.root !== agent.sessionId) held.set(agent.sessionId, agent);
        }
      });
      setAgents(order.map((id) => held.get(id)!));
    });
  };

  useEffect(() => {
    readRef.current();
  }, [key]);

  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const off = onRuntimeEvent((event) => {
      // A pause or a resume anywhere changes what is held. A run that ends clears its durable pause
      // without publishing either (runtime/hub_control.go noteDebugState projects `closed`), and a
      // held sub-agent's own run can end while the conversation it is listed under keeps running, so
      // any run's end is read once more; the burst coalescing below applies to it like the rest.
      if (event.type !== "agent.paused" && event.type !== "agent.resumed" && event.type !== "run.stopped") return;
      clearTimeout(timer);
      timer = setTimeout(() => readRef.current(), SETTLE_MS);
    });
    return () => {
      off();
      clearTimeout(timer);
      // A read in flight lands nowhere.
      generation.current += 1;
    };
  }, []);

  return agents;
}
