import { useCallback, useEffect, useRef, useState, type Dispatch, type SetStateAction } from "react";
import { bridge } from "../../lib/bridge";
import { beginWorkspaceUpdate } from "./useWorkspaceController";
import type {
  Message,
  RuntimeEvent,
  SessionCheckpoint,
  SubagentTreeView,
  WorkflowSummary,
  WorkspaceState,
} from "../../types";

const MESSAGE_PAGE_SIZE = 100;
const MAX_LOADED_MESSAGES = 500;
const NO_MESSAGES: Message[] = [];
const NO_SUBAGENTS: SubagentTreeView = { nodes: [], incomplete: false };
const NO_CHECKPOINTS: SessionCheckpoint[] = [];

// The Wails bridge rejects with "CODE: detail". Network errors may retain a
// same-owner snapshot, but a refusal ends the right to display it.
function checkpointReadRefused(reason: unknown): boolean {
  const code = typeof reason === "object" && reason !== null && "code" in reason
    ? reason.code : /^(?:Error:\s*)?([A-Z_]+):/.exec(String(reason))?.[1];
  return code === "NOT_FOUND" || code === "PERMISSION_DENIED" || code === "NOT_AUTHENTICATED"
    || code === "WORKSPACE_UNTRUSTED" || code === "PRECONDITION_FAILED" || code === "STALE_EPOCH"
    || code === "CONNECTION_CHANGED" || code === "CURSOR_SCOPE_MISMATCH";
}

export type SliceStatus = "idle" | "ready" | "error";

export type ThreadDomainOwner = {
  workspace: string;
  workspaceGeneration: number;
  sessionId: string;
  selectionEpoch: number;
};

type OwnedSlice<T> = {
  owner: ThreadDomainOwner | null;
  status: SliceStatus;
  value: T;
  seq: number;
};

function ownerMatches(a: ThreadDomainOwner | null, b: ThreadDomainOwner): boolean {
  return (
    a !== null &&
    a.workspace === b.workspace &&
    a.workspaceGeneration === b.workspaceGeneration &&
    a.sessionId === b.sessionId &&
    a.selectionEpoch === b.selectionEpoch
  );
}

function sameWorkspaceOwner(a: ThreadDomainOwner, b: ThreadDomainOwner): boolean {
  return a.workspace === b.workspace && a.workspaceGeneration === b.workspaceGeneration;
}

function emptyMessagesSlice(): OwnedSlice<{ messages: Message[]; atLatest: boolean }> {
  return { owner: null, status: "idle", value: { messages: NO_MESSAGES, atLatest: true }, seq: 0 };
}

function emptyWorkflowSlice(): OwnedSlice<WorkflowSummary | null> {
  return { owner: null, status: "idle", value: null, seq: 0 };
}

function emptySubagentsSlice(): OwnedSlice<SubagentTreeView> {
  return { owner: null, status: "idle", value: NO_SUBAGENTS, seq: 0 };
}

type CheckpointSlice = {
  owner: ThreadDomainOwner | null;
  attemptSeq: number;
  authoritativeSeq: number;
  loading: boolean;
  status: SliceStatus;
  error?: unknown;
  value: SessionCheckpoint[];
};

function emptyCheckpointsSlice(): CheckpointSlice {
  return { owner: null, attemptSeq: 0, authoritativeSeq: 0, loading: false, status: "idle", value: NO_CHECKPOINTS };
}

/** Every read decodes the rows anew; one that says the same keeps its object, so it is not drawn again. */
function keepRows(current: readonly Message[], incoming: Message[]): Message[] {
  if (!current.length) return incoming;
  const known = new Map(current.map((message) => [message.seq, message]));
  return incoming.map((message) => {
    const before = known.get(message.seq);
    return before && JSON.stringify(before) === JSON.stringify(message) ? before : message;
  });
}

function mergeMessages(current: Message[], incoming: Message[]): Message[] {
  const bySeq = new Map<number, Message>();
  for (const message of current) bySeq.set(message.seq, message);
  for (const message of keepRows(current, incoming)) bySeq.set(message.seq, message);
  return Array.from(bySeq.values()).sort((a, b) => a.seq - b.seq);
}

type Options = {
  selectedSessionId: string;
  external?: boolean;
  workspace?: string;
  workspaceGeneration?: number;
  setWorkspaceState: Dispatch<SetStateAction<WorkspaceState>>;
  setError: Dispatch<SetStateAction<string>>;
};

/**
 * Authoritative per-thread data domains (messages, workflowSummary, subagents, checkpoints).
 *
 * R3-SOL-02: Each domain owns its own immutable `(workspace, workspaceGeneration, sessionId, selectionEpoch)`
 * stamp and independent status (`idle | ready | error`). A partial authoritative readback (e.g. B's
 * workflowSummary succeeds while B's messagePage fails) updates ONLY the fulfilled domain and NEVER
 * exposes or relabels another thread's or another workspace's transcript.
 */
export function useSessionRuntimeState({
  selectedSessionId,
  external = false,
  workspace = "",
  workspaceGeneration = 0,
  setWorkspaceState,
  setError,
}: Options) {
  const activeOwnerRef = useRef<ThreadDomainOwner>({
    workspace,
    workspaceGeneration,
    sessionId: selectedSessionId,
    selectionEpoch: 1,
  });
  if (
    activeOwnerRef.current.workspace !== workspace ||
    activeOwnerRef.current.workspaceGeneration !== workspaceGeneration ||
    activeOwnerRef.current.sessionId !== selectedSessionId
  ) {
    activeOwnerRef.current = {
      workspace,
      workspaceGeneration,
      sessionId: selectedSessionId,
      selectionEpoch: activeOwnerRef.current.selectionEpoch + 1,
    };
  }
  const activeOwner = activeOwnerRef.current;

  const [messagesSlice, setMessagesSlice] = useState(emptyMessagesSlice);
  const [workflowSlice, setWorkflowSlice] = useState(emptyWorkflowSlice);
  const [subagentsSlice, setSubagentsSlice] = useState(emptySubagentsSlice);
  const [checkpointsSlice, setCheckpointsSlice] = useState(emptyCheckpointsSlice);
  const [loadingOlder, setLoadingOlder] = useState(false);

  type RefreshDomain = "subagents" | "checkpoints";
  type DomainRefresh = { owner: ThreadDomainOwner; inFlight: boolean; dirty: boolean };
  const domainRefreshRef = useRef<Record<RefreshDomain, DomainRefresh | undefined>>({
    subagents: undefined,
    checkpoints: undefined,
  });

  const opSeqRef = useRef(0);
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      // A coalesced refresh belongs to the unmounted tree; drop it so no trailing pass survives.
      domainRefreshRef.current = { subagents: undefined, checkpoints: undefined };
    };
  }, []);

  // Commit helper: each domain commits strictly when still owned by reqOwner and monotonic in seq.
  const commitMessages = useCallback(
    (reqOwner: ThreadDomainOwner, seq: number, next: { messages: Message[]; atLatest: boolean }) => {
      if (!mountedRef.current || !ownerMatches(activeOwnerRef.current, reqOwner)) return;
      setMessagesSlice((prev) => {
        if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
        const messages = ownerMatches(prev.owner, reqOwner) ? keepRows(prev.value.messages, next.messages) : next.messages;
        return { owner: reqOwner, status: "ready", value: { ...next, messages }, seq };
      });
    },
    [],
  );

  const failMessages = useCallback((reqOwner: ThreadDomainOwner, seq: number) => {
    if (!mountedRef.current || !ownerMatches(activeOwnerRef.current, reqOwner)) return;
    setMessagesSlice((prev) => {
      if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
      const keepOwn = ownerMatches(prev.owner, reqOwner) && prev.status === "ready";
      return { owner: reqOwner, status: "error", value: keepOwn ? prev.value : { messages: NO_MESSAGES, atLatest: true }, seq };
    });
  }, []);

  const commitWorkflow = useCallback((reqOwner: ThreadDomainOwner, seq: number, value: WorkflowSummary | null) => {
    if (!mountedRef.current || !ownerMatches(activeOwnerRef.current, reqOwner)) return;
    setWorkflowSlice((prev) => {
      if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
      return { owner: reqOwner, status: "ready", value, seq };
    });
  }, []);

  const failWorkflow = useCallback((reqOwner: ThreadDomainOwner, seq: number) => {
    if (!mountedRef.current || !ownerMatches(activeOwnerRef.current, reqOwner)) return;
    setWorkflowSlice((prev) => {
      if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
      return { owner: reqOwner, status: "error", value: null, seq };
    });
  }, []);

  const commitSubagents = useCallback((reqOwner: ThreadDomainOwner, seq: number, value: SubagentTreeView) => {
    if (!mountedRef.current || !ownerMatches(activeOwnerRef.current, reqOwner)) return;
    setSubagentsSlice((prev) => {
      if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
      return { owner: reqOwner, status: "ready", value, seq };
    });
  }, []);

  const failSubagents = useCallback((reqOwner: ThreadDomainOwner, seq: number) => {
    if (!mountedRef.current || !ownerMatches(activeOwnerRef.current, reqOwner)) return;
    setSubagentsSlice((prev) => {
      if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
      return { owner: reqOwner, status: "error", value: NO_SUBAGENTS, seq };
    });
  }, []);

  // Only the latest attempt can publish data. A transient failure says nothing
  // about access, so it cannot supersede an outstanding refusal.
  const readCheckpoints = useCallback((reqOwner: ThreadDomainOwner, seq: number, sessionId = reqOwner.sessionId) => {
    const read = external ? Promise.resolve(NO_CHECKPOINTS) : bridge.sessionCheckpoints(sessionId, 20);
    if (sessionId !== reqOwner.sessionId) return read;
    setCheckpointsSlice((prev) => ({
      ...(ownerMatches(prev.owner, reqOwner) ? prev : emptyCheckpointsSlice()),
      owner: reqOwner, attemptSeq: seq, loading: true,
    }));

    const settle = (value: SessionCheckpoint[] | null, error?: unknown) => {
      if (!mountedRef.current || !ownerMatches(activeOwnerRef.current, reqOwner)) return;
      const refused = value === null && checkpointReadRefused(error);
      setCheckpointsSlice((prev) => {
        if (!ownerMatches(prev.owner, reqOwner) || seq <= prev.authoritativeSeq) return prev;
        const latest = seq === prev.attemptSeq;
        if (!latest && !refused) return prev;
        return {
          ...prev,
          authoritativeSeq: value !== null || refused ? seq : prev.authoritativeSeq,
          loading: !latest && prev.loading,
          status: value === null ? "error" : "ready",
          error,
          value: value ?? (refused ? NO_CHECKPOINTS : prev.value),
        };
      });
    };
    // Revoke immediately, even when another domain in allSettled is slow.
    // Keep the original rejection for refreshCurrent's caller.
    void read.then((value) => settle(value), (reason) => settle(null, reason));
    return read;
  }, [external]);

  useEffect(() => {
    // Immediately evict previous thread/workspace slices so no stale data survives across switches.
    setLoadingOlder(false);
    setMessagesSlice(emptyMessagesSlice());
    setWorkflowSlice(emptyWorkflowSlice());
    setSubagentsSlice(emptySubagentsSlice());
    setCheckpointsSlice(emptyCheckpointsSlice());

    if (!selectedSessionId) return;

    const reqOwner: ThreadDomainOwner = { ...activeOwnerRef.current };
    const seq = ++opSeqRef.current;
    let cancelled = false;

    void Promise.allSettled([
      bridge.messagePage(selectedSessionId, -1, MESSAGE_PAGE_SIZE),
      external ? null : bridge.workflowSummary(selectedSessionId),
      external ? NO_SUBAGENTS : bridge.subagentTree(selectedSessionId),
      readCheckpoints(reqOwner, seq),
    ]).then(([pageRes, summaryRes, subagentsRes]) => {
      if (cancelled || !ownerMatches(activeOwnerRef.current, reqOwner)) return;
      if (pageRes.status === "fulfilled") commitMessages(reqOwner, seq, { messages: pageRes.value.messages, atLatest: true });
      else failMessages(reqOwner, seq);

      if (summaryRes.status === "fulfilled") commitWorkflow(reqOwner, seq, summaryRes.value);
      else failWorkflow(reqOwner, seq);

      if (subagentsRes.status === "fulfilled") commitSubagents(reqOwner, seq, subagentsRes.value);
      else failSubagents(reqOwner, seq);
    });

    return () => {
      cancelled = true;
    };
  }, [
    selectedSessionId,
    external,
    workspace,
    workspaceGeneration,
    commitMessages,
    failMessages,
    commitWorkflow,
    failWorkflow,
    commitSubagents,
    failSubagents,
    readCheckpoints,
  ]);

  const reset = useCallback(() => {
    setLoadingOlder(false);
    setMessagesSlice(emptyMessagesSlice());
    setWorkflowSlice(emptyWorkflowSlice());
    setSubagentsSlice(emptySubagentsSlice());
    setCheckpointsSlice(emptyCheckpointsSlice());
  }, []);

  const replaceWorkflowSummary = useCallback((summary: WorkflowSummary | null) => {
    const reqOwner: ThreadDomainOwner = { ...activeOwnerRef.current };
    const seq = ++opSeqRef.current;
    commitWorkflow(reqOwner, seq, summary);
  }, [commitWorkflow]);

  const refreshCurrent = useCallback(async (sessionId = selectedSessionId) => {
    if (!sessionId) return;
    const reqOwner: ThreadDomainOwner = { ...activeOwnerRef.current };
    const targetsActiveThread = reqOwner.sessionId === sessionId;
    const seq = ++opSeqRef.current;
    const commitWorkspace = beginWorkspaceUpdate(setWorkspaceState);
    // R3-D2 + R3-SOL-02: Read each authoritative domain independently and commit ONLY fulfilled
    // slices whose owner still matches `(workspace, workspaceGeneration, sessionId, selectionEpoch)`.
    const [sessionRes, pageRes, summaryRes, subagentsRes, checkpointsRes] = await Promise.allSettled([
      bridge.getSession(sessionId),
      bridge.messagePage(sessionId, -1, MESSAGE_PAGE_SIZE),
      external ? null : bridge.workflowSummary(sessionId),
      external ? NO_SUBAGENTS : bridge.subagentTree(sessionId),
      readCheckpoints(reqOwner, seq, sessionId),
    ]);
    if (targetsActiveThread && ownerMatches(activeOwnerRef.current, reqOwner)) {
      if (pageRes.status === "fulfilled") commitMessages(reqOwner, seq, { messages: pageRes.value.messages, atLatest: true });
      else failMessages(reqOwner, seq);

      if (summaryRes.status === "fulfilled") commitWorkflow(reqOwner, seq, summaryRes.value);
      else failWorkflow(reqOwner, seq);

      if (subagentsRes.status === "fulfilled") commitSubagents(reqOwner, seq, subagentsRes.value);
      else failSubagents(reqOwner, seq);
    }
    if (sessionRes.status === "fulfilled" && sameWorkspaceOwner(activeOwnerRef.current, reqOwner)) {
      const session = sessionRes.value;
      commitWorkspace((current) => ({
        ...current,
        sessions: current.sessions.map((item) => item.id === session.id ? session : item),
      }));
    }
    const firstFailure = [sessionRes, pageRes, summaryRes, subagentsRes, checkpointsRes].find(
      (res): res is PromiseRejectedResult => res.status === "rejected",
    );
    if (firstFailure) throw firstFailure.reason;
  }, [
    selectedSessionId,
    external,
    setWorkspaceState,
    commitMessages,
    failMessages,
    commitWorkflow,
    failWorkflow,
    commitSubagents,
    failSubagents,
    readCheckpoints,
  ]);

  const ownMessagesReady = ownerMatches(messagesSlice.owner, activeOwner) && messagesSlice.status === "ready";
  const currentMessages = ownMessagesReady ? messagesSlice.value.messages : NO_MESSAGES;
  const currentAtLatest = ownMessagesReady ? messagesSlice.value.atLatest : true;

  const loadOlder = useCallback(async () => {
    if (!selectedSessionId || loadingOlder || !ownMessagesReady || currentMessages.length === 0) return;
    const before = currentMessages[0].seq;
    if (before <= 0) return;

    const reqOwner: ThreadDomainOwner = { ...activeOwnerRef.current };
    const seq = ++opSeqRef.current;
    setLoadingOlder(true);
    try {
      const page = await bridge.messagePage(selectedSessionId, before, MESSAGE_PAGE_SIZE);
      if (!mountedRef.current || !ownerMatches(activeOwnerRef.current, reqOwner)) return;
      setMessagesSlice((prev) => {
        if (!ownerMatches(prev.owner, reqOwner)) return prev;
        const merged = mergeMessages(page.messages, prev.value.messages);
        if (merged.length > MAX_LOADED_MESSAGES) {
          return { owner: reqOwner, status: "ready", value: { messages: merged.slice(0, MAX_LOADED_MESSAGES), atLatest: false }, seq };
        }
        return { owner: reqOwner, status: "ready", value: { messages: merged, atLatest: prev.value.atLatest }, seq };
      });
    } catch (err) {
      if (mountedRef.current && ownerMatches(activeOwnerRef.current, reqOwner)) setError(String(err));
    } finally {
      if (mountedRef.current && ownerMatches(activeOwnerRef.current, reqOwner)) setLoadingOlder(false);
    }
  }, [currentMessages, loadingOlder, ownMessagesReady, selectedSessionId, setError]);

  const jumpToLatest = useCallback(async () => {
    if (!selectedSessionId) return;
    const reqOwner: ThreadDomainOwner = { ...activeOwnerRef.current };
    const seq = ++opSeqRef.current;
    setLoadingOlder(true);
    try {
      const page = await bridge.messagePage(selectedSessionId, -1, MESSAGE_PAGE_SIZE);
      if (!mountedRef.current || !ownerMatches(activeOwnerRef.current, reqOwner)) return;
      commitMessages(reqOwner, seq, { messages: page.messages, atLatest: true });
    } catch (err) {
      if (mountedRef.current && ownerMatches(activeOwnerRef.current, reqOwner)) setError(String(err));
    } finally {
      if (mountedRef.current && ownerMatches(activeOwnerRef.current, reqOwner)) setLoadingOlder(false);
    }
  }, [commitMessages, selectedSessionId, setError]);

  const mergeNewest = useCallback((reqOwner: ThreadDomainOwner, seq: number, incoming: Message[]) => {
    setMessagesSlice((prev) => {
      if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
      const base = ownerMatches(prev.owner, reqOwner) && prev.status === "ready" ? prev.value.messages : NO_MESSAGES;
      return {
        owner: reqOwner,
        status: "ready",
        value: { messages: mergeMessages(base, incoming).slice(-MAX_LOADED_MESSAGES), atLatest: true },
        seq,
      };
    });
  }, []);

  /** An answer became a row: only the rows are read. A read that fails is made up for by the run's next event. */
  const loadNewest = useCallback(() => {
    const reqOwner: ThreadDomainOwner = { ...activeOwnerRef.current };
    if (!reqOwner.sessionId || !currentAtLatest) return;
    const seq = ++opSeqRef.current;
    bridge.messagePage(reqOwner.sessionId, -1, MESSAGE_PAGE_SIZE).then((page) => {
      if (mountedRef.current && ownerMatches(activeOwnerRef.current, reqOwner)) mergeNewest(reqOwner, seq, page.messages);
    }, () => undefined);
  }, [currentAtLatest, mergeNewest]);

  const handleRuntimeEvent = useCallback((event: RuntimeEvent) => {
    const reqOwner: ThreadDomainOwner = { ...activeOwnerRef.current };
    if (!reqOwner.sessionId || event.sessionId !== reqOwner.sessionId) return;

    if (
      !external && (event.type === "subagent.spawned" ||
      event.type === "subagent.event" ||
      event.type === "subagent.stopped")
    ) {
      const refreshDomain = (domain: RefreshDomain) => {
        const current = domainRefreshRef.current[domain];
        if (current && ownerMatches(current.owner, reqOwner) && current.inFlight) {
          current.dirty = true;
          return;
        }
        const refresh: DomainRefresh = { owner: reqOwner, inFlight: true, dirty: false };
        domainRefreshRef.current[domain] = refresh;
        const seq = ++opSeqRef.current;
        const read = domain === "subagents"
          ? bridge.subagentTree(reqOwner.sessionId).then(
            (value) => commitSubagents(reqOwner, seq, value),
            () => failSubagents(reqOwner, seq),
          )
          : readCheckpoints(reqOwner, seq);
        const finish = () => {
          if (domainRefreshRef.current[domain] !== refresh) return;
          if (!mountedRef.current || !ownerMatches(activeOwnerRef.current, reqOwner)) {
            domainRefreshRef.current[domain] = undefined;
            return;
          }
          if (refresh.dirty) {
            refresh.dirty = false;
            refresh.inFlight = false;
            refreshDomain(domain);
          } else {
            domainRefreshRef.current[domain] = undefined;
          }
        };
        void read.then(finish, finish);
      };
      refreshDomain("subagents");
      refreshDomain("checkpoints");
    }

    if (
      event.type === "session.complete" ||
      (external && (event.type === "session.message" || event.type === "run.stopped")) ||
      event.type === "session.interrupted" ||
      event.type === "tool.end" ||
      event.type === "workflow.transition" ||
      event.type === "workflow.gate_waiting" ||
      event.type === "workflow.approved"
    ) {
      const seq = ++opSeqRef.current;
      const shouldFetchMessages = currentAtLatest;
      void Promise.allSettled([
        shouldFetchMessages ? bridge.messagePage(reqOwner.sessionId, -1, MESSAGE_PAGE_SIZE) : Promise.resolve(null),
        external ? null : bridge.workflowSummary(reqOwner.sessionId),
      ]).then(([pageRes, summaryRes]) => {
        if (!mountedRef.current || !ownerMatches(activeOwnerRef.current, reqOwner)) return;
        if (pageRes.status === "fulfilled" && pageRes.value) {
          mergeNewest(reqOwner, seq, pageRes.value.messages);
        }
        if (summaryRes.status === "fulfilled") {
          commitWorkflow(reqOwner, seq, summaryRes.value);
        }
      });
    }
  }, [commitSubagents, commitWorkflow, currentAtLatest, external, failSubagents, mergeNewest, readCheckpoints]);

  const ownWorkflow = ownerMatches(workflowSlice.owner, activeOwner) && workflowSlice.status === "ready";
  const ownSubagents = ownerMatches(subagentsSlice.owner, activeOwner) && subagentsSlice.status === "ready";
  const currentCheckpoints = ownerMatches(checkpointsSlice.owner, activeOwner) ? checkpointsSlice : null;

  return {
    messages: currentMessages,
    atLatest: currentAtLatest,
    loadingOlder,
    workflowSummary: ownWorkflow ? workflowSlice.value : null,
    subagents: (ownSubagents ? subagentsSlice.value : NO_SUBAGENTS).nodes,
    subagentsIncomplete: ownerMatches(subagentsSlice.owner, activeOwner) && (subagentsSlice.value.incomplete || subagentsSlice.status === "error"),
    checkpoints: currentCheckpoints?.value ?? NO_CHECKPOINTS,
    loadingCheckpoints: currentCheckpoints?.loading ?? false,
    checkpointError: currentCheckpoints?.error,
    sliceStatus: {
      messages: ownerMatches(messagesSlice.owner, activeOwner) ? messagesSlice.status : "idle",
      workflow: ownerMatches(workflowSlice.owner, activeOwner) ? workflowSlice.status : "idle",
      subagents: ownerMatches(subagentsSlice.owner, activeOwner) ? subagentsSlice.status : "idle",
      checkpoints: currentCheckpoints?.status ?? "idle",
    } as Record<"messages" | "workflow" | "subagents" | "checkpoints", SliceStatus>,
    refreshCurrent,
    loadOlder,
    jumpToLatest,
    loadNewest,
    handleRuntimeEvent,
    reset,
    replaceWorkflowSummary,
  };
}
