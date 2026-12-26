import { useEffect, useState, type Dispatch, type SetStateAction } from "react";
import { bridge, onRuntimeEvent } from "../../lib/bridge";
import type { RuntimeEvent, WorkspaceState } from "../../types";
import { currentWorkspaceGeneration, readWorkspace } from "./useWorkspaceController";

const MAX_VISIBLE_EVENTS = 180;

type Options = {
  selectedSessionId: string;
  workspaceGeneration?: number;
  setWorkspaceState: Dispatch<SetStateAction<WorkspaceState>>;
  refreshLSPStatus: () => Promise<void>;
  handleSessionRuntimeEvent: (event: RuntimeEvent) => void;
};

/** A conversation's events: its own and the window's, none of another thread's. */
export function eventsOf(events: RuntimeEvent[], sessionId: string) {
  return events.filter((event) => !sessionId || !event.sessionId || event.sessionId === sessionId);
}

export function useRuntimeEvents({
  selectedSessionId,
  workspaceGeneration,
  setWorkspaceState,
  refreshLSPStatus,
  handleSessionRuntimeEvent,
}: Options) {
  const [buffer, setBuffer] = useState<{ generation?: number; events: RuntimeEvent[] }>({ events: [] });

  // The daemon streams one session's events, so the window watches the thread it shows. The next watch
  // replaces the previous one in the backend; no cleanup stop, which could land after the replacement.
  useEffect(() => {
    void bridge.watchSessionEvents(selectedSessionId).catch(() => undefined);
  }, [selectedSessionId, workspaceGeneration]);

  useEffect(() => onRuntimeEvent((event) => {
    const currentGeneration = workspaceGeneration === undefined ? undefined : currentWorkspaceGeneration(setWorkspaceState) ?? workspaceGeneration;
    if (currentGeneration !== undefined && (event.workspaceGeneration !== currentGeneration || workspaceGeneration !== currentGeneration)) return;
    setBuffer((current) => ({
      generation: workspaceGeneration,
      events: [...(current.generation === workspaceGeneration ? current.events : []), event].slice(-MAX_VISIBLE_EVENTS),
    }));

    if (
      event.type === "run.started" ||
      event.type === "run.stopped" ||
      event.type === "session.complete" ||
      event.type === "session.title" ||
      event.type === "session.interrupted" ||
      event.type === "workflow.gate_waiting" ||
      event.type === "workflow.approved"
    ) {
      void readWorkspace(setWorkspaceState).catch(() => undefined);
    }

    // Core reports each server's lifecycle (started, ready, idle_stop, crashed, evicted, unavailable,
    // stopped) for the whole workspace; any of them changes a listed server's state.
    if (
      event.type.startsWith("lsp.") ||
      (event.type === "tool.end" && event.sessionId === selectedSessionId)
    ) {
      void refreshLSPStatus();
    }

    handleSessionRuntimeEvent(event);
  }), [
    handleSessionRuntimeEvent,
    refreshLSPStatus,
    selectedSessionId,
    setWorkspaceState,
    workspaceGeneration,
  ]);

  return {
    events: buffer.generation === workspaceGeneration ? buffer.events : [],
    clearEvents: () => setBuffer({ generation: workspaceGeneration, events: [] }),
  };
}
