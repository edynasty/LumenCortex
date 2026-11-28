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

/** The live agents of one Hub view that are held at a boundary. */
export function pausedOf(root: string, agents: readonly HubAgent[]): PausedAgent[] {
  return agents
    .filter((agent) => agent.live && agent.state === "paused")
    .map((agent) => {
      const recorded = agent.paused && agent.paused.runId === agent.runId ? agent.paused : undefined;
      return {
        root,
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
      const seen = new Set<string>();
      const next: PausedAgent[] = [];
      results.forEach((result, index) => {
        if (result.status !== "fulfilled") return;
        for (const agent of pausedOf(roots[index], result.value.agents ?? [])) {
          // A sub-agent's own run is also in its parent's tree: list it once.
          if (seen.has(agent.sessionId)) continue;
          seen.add(agent.sessionId);
          next.push(agent);
        }
      });
      setAgents(next);
    });
  };

  useEffect(() => {
    readRef.current();
  }, [key]);

  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const off = onRuntimeEvent((event) => {
      if (event.type !== "agent.paused" && event.type !== "agent.resumed") return;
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
