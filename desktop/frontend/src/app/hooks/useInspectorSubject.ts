/*
 * What the Agents inspector is about (module-2-agents/DESIGN.md §8): the session it is pinned to, else
 * the session of the tab in front, else the project (no session). The panes that read Core by session
 * id read the subject's. The tab in front already holds its session's subagents and checkpoints (its
 * conversation); a pinned session elsewhere has them read here, and read again on its own run events.
 */
import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { isExternal } from "./useHarness";
import type { RuntimeEvent, Session, SessionCheckpoint, SubagentNode } from "../../types";

/** The session the inspector shows: pinned and still in the session list, else the one in front ("" for none). */
export function inspectorSubject(pin: string, frontSessionId: string, sessions: readonly Session[]): { sessionId: string; pinned: boolean } {
  if (pin && sessions.some((session) => session.id === pin)) return { sessionId: pin, pinned: true };
  return { sessionId: frontSessionId, pinned: false };
}

/** The run events after which a pinned session's subagents and checkpoints are read again: the same as the thread in front's. */
const REREAD = new Set(["subagent.spawned", "subagent.event", "subagent.stopped"]);

type Front = { subagents: SubagentNode[]; subagentsIncomplete: boolean; checkpoints: SessionCheckpoint[] };
type Loaded = Front & { sessionId: string };

const NONE: Loaded = { sessionId: "", subagents: [], subagentsIncomplete: false, checkpoints: [] };

/** What the inspector shows. `elsewhere`: pinned to a session other than the one in front. */
export type InspectorSubject = {
  /** The subject session, or "" when the subject is the project. */
  sessionId: string;
  pinned: boolean;
  elsewhere: boolean;
  subagents: SubagentNode[];
  subagentsIncomplete: boolean;
  checkpoints: SessionCheckpoint[];
};

export function useInspectorSubject(input: { pin: string; frontSessionId: string; sessions: readonly Session[]; front: Front }): InspectorSubject & {
  /** Hears every run event; re-reads a pinned session's subagents and checkpoints after its own. */
  handleRuntimeEvent: (event: RuntimeEvent) => void;
} {
  const { sessionId, pinned } = inspectorSubject(input.pin, input.frontSessionId, input.sessions);
  const elsewhere = sessionId !== "" && sessionId !== input.frontSessionId;
  const [loaded, setLoaded] = useState<Loaded>(NONE);
  // Reads check the subject they were made for before writing: the pin may move first.
  const target = useRef("");
  const nativePin = elsewhere && !isExternal(input.sessions.find((session) => session.id === sessionId));
  target.current = nativePin ? sessionId : "";

  const read = useCallback((id: string) => {
    void Promise.allSettled([bridge.subagentTree(id), bridge.sessionCheckpoints(id, 20)]).then(([tree, checkpoints]) => {
      if (target.current !== id) return;
      setLoaded({
        sessionId: id,
        subagents: tree.status === "fulfilled" ? tree.value.nodes : NONE.subagents,
        subagentsIncomplete: tree.status === "rejected" || tree.value.incomplete,
        checkpoints: checkpoints.status === "fulfilled" ? checkpoints.value : NONE.checkpoints,
      });
    });
  }, []);

  useEffect(() => {
    if (nativePin) read(sessionId);
  }, [nativePin, read, sessionId]);

  const handleRuntimeEvent = useCallback((event: RuntimeEvent) => {
    const id = target.current;
    if (id && event.sessionId === id && REREAD.has(event.type)) read(id);
  }, [read]);

  // Until its own data has arrived, a pinned session shows none rather than the previous subject's.
  const own = elsewhere ? (nativePin && loaded.sessionId === sessionId ? loaded : NONE) : input.front;
  return { sessionId, pinned, elsewhere, subagents: own.subagents, subagentsIncomplete: own.subagentsIncomplete, checkpoints: own.checkpoints, handleRuntimeEvent };
}
