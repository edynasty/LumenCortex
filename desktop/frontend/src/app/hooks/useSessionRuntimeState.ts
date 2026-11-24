import { useCallback, useEffect, useRef, useState, type Dispatch, type SetStateAction } from "react";
import { bridge } from "../../lib/bridge";
import type {
  Message,
  RuntimeEvent,
  SessionCheckpoint,
  SubagentNode,
  WorkflowSummary,
  WorkspaceState,
} from "../../types";

const MESSAGE_PAGE_SIZE = 100;
const MAX_LOADED_MESSAGES = 500;
const NO_MESSAGES: Message[] = [];
const NO_SUBAGENTS: SubagentNode[] = [];
const NO_CHECKPOINTS: SessionCheckpoint[] = [];

function mergeMessages(current: Message[], incoming: Message[]): Message[] {
  const bySeq = new Map<number, Message>();
  for (const message of current) bySeq.set(message.seq, message);
  for (const message of incoming) bySeq.set(message.seq, message);
  return Array.from(bySeq.values()).sort((a, b) => a.seq - b.seq);
}

type Options = {
  selectedSessionId: string;
  setWorkspaceState: Dispatch<SetStateAction<WorkspaceState>>;
  setError: Dispatch<SetStateAction<string>>;
};

export function useSessionRuntimeState({
  selectedSessionId,
  setWorkspaceState,
  setError,
}: Options) {
  const [messages, setMessages] = useState<Message[]>([]);
  const [atLatest, setAtLatest] = useState(true);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [workflowSummary, setWorkflowSummary] = useState<WorkflowSummary | null>(null);
  const [subagents, setSubagents] = useState<SubagentNode[]>([]);
  const [checkpoints, setCheckpoints] = useState<SessionCheckpoint[]>([]);
  // The session the loaded data belongs to: until it matches the selection, the previous thread's
  // data is not shown, so a tab switch never flashes another thread's messages.
  const [dataSessionId, setDataSessionId] = useState("");
  // Async reads check the selection they were made for before writing: a tab switch may land first.
  const selectedRef = useRef(selectedSessionId);
  selectedRef.current = selectedSessionId;

  useEffect(() => {
    // A request still in flight for the previous thread must not leave the new one looking busy.
    setLoadingOlder(false);
    if (!selectedSessionId) {
      setMessages([]);
      setAtLatest(true);
      setWorkflowSummary(null);
      setSubagents([]);
      setCheckpoints([]);
      setDataSessionId("");
      return;
    }

    let cancelled = false;
    Promise.all([
      bridge.messagePage(selectedSessionId, -1, MESSAGE_PAGE_SIZE),
      bridge.workflowSummary(selectedSessionId),
      bridge.subagentTree(selectedSessionId),
      bridge.sessionCheckpoints(selectedSessionId, 20),
    ]).then(([page, summary, nextSubagents, nextCheckpoints]) => {
      if (cancelled) return;
      setMessages(page.messages);
      setAtLatest(true);
      setWorkflowSummary(summary);
      setSubagents(nextSubagents);
      setCheckpoints(nextCheckpoints);
      setDataSessionId(selectedSessionId);
    }).catch(() => undefined);

    return () => {
      cancelled = true;
    };
  }, [selectedSessionId]);

  const reset = useCallback(() => {
    setMessages([]);
    setAtLatest(true);
    setLoadingOlder(false);
    setWorkflowSummary(null);
    setSubagents([]);
    setCheckpoints([]);
  }, []);

  const replaceWorkflowSummary = useCallback((summary: WorkflowSummary | null) => {
    setWorkflowSummary(summary);
  }, []);

  const refreshCurrent = useCallback(async (sessionId = selectedSessionId) => {
    if (!sessionId) return;
    const [session, page, summary, nextSubagents, nextCheckpoints] = await Promise.all([
      bridge.getSession(sessionId),
      bridge.messagePage(sessionId, -1, MESSAGE_PAGE_SIZE),
      bridge.workflowSummary(sessionId),
      bridge.subagentTree(sessionId),
      bridge.sessionCheckpoints(sessionId, 20),
    ]);
    if (selectedRef.current === sessionId) {
      setMessages(page.messages);
      setAtLatest(true);
      setWorkflowSummary(summary);
      setSubagents(nextSubagents);
      setCheckpoints(nextCheckpoints);
      setDataSessionId(sessionId);
    }
    setWorkspaceState((current) => ({
      ...current,
      sessions: current.sessions.map((item) => item.id === session.id ? session : item),
    }));
  }, [selectedSessionId, setWorkspaceState]);

  const loadOlder = useCallback(async () => {
    if (!selectedSessionId || loadingOlder || messages.length === 0 || dataSessionId !== selectedSessionId) return;
    const before = messages[0].seq;
    if (before <= 0) return;

    setLoadingOlder(true);
    try {
      const page = await bridge.messagePage(selectedSessionId, before, MESSAGE_PAGE_SIZE);
      if (selectedRef.current !== selectedSessionId) return;
      setDataSessionId(selectedSessionId);
      setMessages((current) => {
        const merged = mergeMessages(page.messages, current);
        if (merged.length > MAX_LOADED_MESSAGES) {
          setAtLatest(false);
          return merged.slice(0, MAX_LOADED_MESSAGES);
        }
        return merged;
      });
    } catch (err) {
      if (selectedRef.current === selectedSessionId) setError(String(err));
    } finally {
      if (selectedRef.current === selectedSessionId) setLoadingOlder(false);
    }
  }, [dataSessionId, loadingOlder, messages, selectedSessionId, setError]);

  const jumpToLatest = useCallback(async () => {
    if (!selectedSessionId) return;
    setLoadingOlder(true);
    try {
      const page = await bridge.messagePage(selectedSessionId, -1, MESSAGE_PAGE_SIZE);
      if (selectedRef.current !== selectedSessionId) return;
      setMessages(page.messages);
      setAtLatest(true);
      setDataSessionId(selectedSessionId);
    } catch (err) {
      if (selectedRef.current === selectedSessionId) setError(String(err));
    } finally {
      if (selectedRef.current === selectedSessionId) setLoadingOlder(false);
    }
  }, [selectedSessionId, setError]);

  const handleRuntimeEvent = useCallback((event: RuntimeEvent) => {
    // Data still held from the previous thread must not be merged with this thread's events.
    const stale = dataSessionId !== "" && dataSessionId !== selectedSessionId;
    if (!selectedSessionId || event.sessionId !== selectedSessionId || stale) return;

    if (
      event.type === "subagent.spawned" ||
      event.type === "subagent.event" ||
      event.type === "subagent.stopped"
    ) {
      Promise.all([
        bridge.subagentTree(selectedSessionId),
        bridge.sessionCheckpoints(selectedSessionId, 20),
      ]).then(([nextSubagents, nextCheckpoints]) => {
        setSubagents(nextSubagents);
        setCheckpoints(nextCheckpoints);
      }).catch(() => undefined);
    }

    if (
      event.type === "session.complete" ||
      event.type === "session.interrupted" ||
      event.type === "tool.end" ||
      event.type === "workflow.transition" ||
      event.type === "workflow.gate_waiting" ||
      event.type === "workflow.approved"
    ) {
      Promise.all([
        atLatest ? bridge.messagePage(selectedSessionId, -1, MESSAGE_PAGE_SIZE) : Promise.resolve(null),
        bridge.workflowSummary(selectedSessionId),
      ]).then(([page, summary]) => {
        if (page) {
          setMessages((current) =>
            mergeMessages(current, page.messages).slice(-MAX_LOADED_MESSAGES)
          );
        }
        setWorkflowSummary(summary);
      }).catch(() => undefined);
    }
  }, [atLatest, dataSessionId, selectedSessionId]);

  const shown = dataSessionId === selectedSessionId;
  return {
    messages: shown ? messages : NO_MESSAGES,
    atLatest: shown ? atLatest : true,
    loadingOlder,
    workflowSummary: shown ? workflowSummary : null,
    subagents: shown ? subagents : NO_SUBAGENTS,
    checkpoints: shown ? checkpoints : NO_CHECKPOINTS,
    refreshCurrent,
    loadOlder,
    jumpToLatest,
    handleRuntimeEvent,
    reset,
    replaceWorkflowSummary,
  };
}
