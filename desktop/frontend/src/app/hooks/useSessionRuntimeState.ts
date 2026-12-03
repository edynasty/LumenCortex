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
  const refreshSeqRef = useRef(0);
  const appliedSeqRef = useRef({ messages: 0, workflow: 0, subagents: 0, checkpoints: 0 });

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
    const seq = ++refreshSeqRef.current;
    // R3-D2: Read each authoritative slice independently so a failure in messagePage/getSession
    // never drops a fresh workflowSummary (and vice versa).
    const [sessionRes, pageRes, summaryRes, subagentsRes, checkpointsRes] = await Promise.allSettled([
      bridge.getSession(sessionId),
      bridge.messagePage(sessionId, -1, MESSAGE_PAGE_SIZE),
      bridge.workflowSummary(sessionId),
      bridge.subagentTree(sessionId),
      bridge.sessionCheckpoints(sessionId, 20),
    ]);
    if (selectedRef.current === sessionId) {
      let appliedAny = false;
      if (pageRes.status === "fulfilled" && seq >= appliedSeqRef.current.messages) {
        appliedSeqRef.current.messages = seq;
        setMessages(pageRes.value.messages);
        setAtLatest(true);
        appliedAny = true;
      }
      if (summaryRes.status === "fulfilled" && seq >= appliedSeqRef.current.workflow) {
        appliedSeqRef.current.workflow = seq;
        setWorkflowSummary(summaryRes.value);
        appliedAny = true;
      }
      if (subagentsRes.status === "fulfilled" && seq >= appliedSeqRef.current.subagents) {
        appliedSeqRef.current.subagents = seq;
        setSubagents(subagentsRes.value);
        appliedAny = true;
      }
      if (checkpointsRes.status === "fulfilled" && seq >= appliedSeqRef.current.checkpoints) {
        appliedSeqRef.current.checkpoints = seq;
        setCheckpoints(checkpointsRes.value);
        appliedAny = true;
      }
      if (appliedAny) setDataSessionId(sessionId);
    }
    if (sessionRes.status === "fulfilled") {
      const session = sessionRes.value;
      setWorkspaceState((current) => ({
        ...current,
        sessions: current.sessions.map((item) => item.id === session.id ? session : item),
      }));
    }
    const firstFailure = [sessionRes, pageRes, summaryRes, subagentsRes, checkpointsRes].find(
      (res): res is PromiseRejectedResult => res.status === "rejected",
    );
    if (firstFailure) throw firstFailure.reason;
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

    const eventSession = selectedSessionId;
    if (
      event.type === "subagent.spawned" ||
      event.type === "subagent.event" ||
      event.type === "subagent.stopped"
    ) {
      Promise.all([
        bridge.subagentTree(eventSession),
        bridge.sessionCheckpoints(eventSession, 20),
      ]).then(([nextSubagents, nextCheckpoints]) => {
        if (selectedRef.current !== eventSession) return;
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
      Promise.allSettled([
        atLatest ? bridge.messagePage(eventSession, -1, MESSAGE_PAGE_SIZE) : Promise.resolve(null),
        bridge.workflowSummary(eventSession),
      ]).then(([pageRes, summaryRes]) => {
        if (selectedRef.current !== eventSession) return;
        if (pageRes.status === "fulfilled" && pageRes.value) {
          setMessages((current) =>
            mergeMessages(current, pageRes.value!.messages).slice(-MAX_LOADED_MESSAGES)
          );
        }
        if (summaryRes.status === "fulfilled") {
          setWorkflowSummary(summaryRes.value);
        }
      });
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
