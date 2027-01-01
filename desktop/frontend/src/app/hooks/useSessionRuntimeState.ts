import { useCallback, useEffect, useRef, useState, type Dispatch, type SetStateAction } from "react";
import { bridge } from "../../lib/bridge";
import { onSessionInvalidated } from "../../lib/session-invalidation";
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
  const resetSeqRef = useRef(0);
  const pagingSeqRef = useRef(0);
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      // A coalesced refresh belongs to the unmounted tree; drop it so no trailing pass survives.
      domainRefreshRef.current = { subagents: undefined, checkpoints: undefined };
    };
  }, []);

  // Reset also invalidates reads from a discarded StrictMode effect with the very same owner.
  const isCurrent = useCallback((owner: ThreadDomainOwner, seq: number) => (
    mountedRef.current && seq > resetSeqRef.current && ownerMatches(activeOwnerRef.current, owner)
  ), []);

  // A newer message snapshot supersedes pending pagination, but not the other way around.
  const finishPaging = useCallback((seq: number) => {
    if (!pagingSeqRef.current || seq < pagingSeqRef.current) return;
    pagingSeqRef.current = 0;
    setLoadingOlder(false);
  }, []);

  // Commit helper: each domain commits strictly when still owned by reqOwner and monotonic in seq.
  const commitMessages = useCallback(
    (reqOwner: ThreadDomainOwner, seq: number, next: { messages: Message[]; atLatest: boolean }) => {
      if (!isCurrent(reqOwner, seq)) return;
      finishPaging(seq);
      setMessagesSlice((prev) => {
        if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
        const messages = ownerMatches(prev.owner, reqOwner) ? keepRows(prev.value.messages, next.messages) : next.messages;
        return { owner: reqOwner, status: "ready", value: { ...next, messages }, seq };
      });
    },
    [finishPaging, isCurrent],
  );

  const failMessages = useCallback((reqOwner: ThreadDomainOwner, seq: number) => {
    if (!isCurrent(reqOwner, seq)) return;
    finishPaging(seq);
    setMessagesSlice((prev) => {
      if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
      const keepOwn = ownerMatches(prev.owner, reqOwner) && prev.status === "ready";
      return { owner: reqOwner, status: "error", value: keepOwn ? prev.value : { messages: NO_MESSAGES, atLatest: true }, seq };
    });
  }, [finishPaging, isCurrent]);

  const commitWorkflow = useCallback((reqOwner: ThreadDomainOwner, seq: number, value: WorkflowSummary | null) => {
    if (!isCurrent(reqOwner, seq)) return;
    setWorkflowSlice((prev) => {
      if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
      return { owner: reqOwner, status: "ready", value, seq };
    });
  }, [isCurrent]);

  const failWorkflow = useCallback((reqOwner: ThreadDomainOwner, seq: number) => {
    if (!isCurrent(reqOwner, seq)) return;
    setWorkflowSlice((prev) => {
      if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
      return { owner: reqOwner, status: "error", value: null, seq };
    });
  }, [isCurrent]);

  const commitSubagents = useCallback((reqOwner: ThreadDomainOwner, seq: number, value: SubagentTreeView) => {
    if (!isCurrent(reqOwner, seq)) return;
    setSubagentsSlice((prev) => {
      if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
      return { owner: reqOwner, status: "ready", value, seq };
    });
  }, [isCurrent]);

  const failSubagents = useCallback((reqOwner: ThreadDomainOwner, seq: number) => {
    if (!isCurrent(reqOwner, seq)) return;
    setSubagentsSlice((prev) => {
      if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
      return { owner: reqOwner, status: "error", value: NO_SUBAGENTS, seq };
    });
  }, [isCurrent]);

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
      if (!isCurrent(reqOwner, seq)) return;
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
  }, [external, isCurrent]);

  // Publish each domain as it settles. Keep the original promises so an explicit refresh still
  // waits for all reads and reports the first failure in request order, even off the active thread.
  const readThread = useCallback((reqOwner: ThreadDomainOwner, sessionId = reqOwner.sessionId) => {
    const seq = ++opSeqRef.current;
    const page = bridge.messagePage(sessionId, -1, MESSAGE_PAGE_SIZE);
    const workflow = external ? Promise.resolve(null) : bridge.workflowSummary(sessionId);
    const subagents = external ? Promise.resolve(NO_SUBAGENTS) : bridge.subagentTree(sessionId);
    if (sessionId === reqOwner.sessionId) {
      void page.then(
        (value) => commitMessages(reqOwner, seq, { messages: value.messages, atLatest: true }),
        () => failMessages(reqOwner, seq),
      );
      void workflow.then(
        (value) => commitWorkflow(reqOwner, seq, value),
        () => failWorkflow(reqOwner, seq),
      );
      void subagents.then(
        (value) => commitSubagents(reqOwner, seq, value),
        () => failSubagents(reqOwner, seq),
      );
    }
    return [page, workflow, subagents, readCheckpoints(reqOwner, seq, sessionId)] as const;
  }, [external, commitMessages, failMessages, commitWorkflow, failWorkflow, commitSubagents, failSubagents, readCheckpoints]);

  const reset = useCallback(() => {
    resetSeqRef.current = opSeqRef.current;
    domainRefreshRef.current = { subagents: undefined, checkpoints: undefined };
    pagingSeqRef.current = 0;
    setLoadingOlder(false);
    setMessagesSlice(emptyMessagesSlice());
    setWorkflowSlice(emptyWorkflowSlice());
    setSubagentsSlice(emptySubagentsSlice());
    setCheckpointsSlice(emptyCheckpointsSlice());
  }, []);

  useEffect(() => {
    reset();
    if (selectedSessionId) readThread(activeOwnerRef.current);
  }, [selectedSessionId, workspace, workspaceGeneration, readThread, reset]);

  const replaceWorkflowSummary = useCallback((summary: WorkflowSummary | null) => {
    const reqOwner: ThreadDomainOwner = { ...activeOwnerRef.current };
    const seq = ++opSeqRef.current;
    commitWorkflow(reqOwner, seq, summary);
  }, [commitWorkflow]);

  const refreshCurrent = useCallback(async (sessionId = selectedSessionId) => {
    if (!sessionId) return;
    const reqOwner: ThreadDomainOwner = { ...activeOwnerRef.current };
    const commitWorkspace = beginWorkspaceUpdate(setWorkspaceState);
    const sessionRead = bridge.getSession(sessionId).then((session) => {
      if (!mountedRef.current || !sameWorkspaceOwner(activeOwnerRef.current, reqOwner)) return;
      commitWorkspace((current) => ({
        ...current,
        sessions: current.sessions.map((item) => item.id === session.id ? session : item),
      }));
    });
    const results = await Promise.allSettled([sessionRead, ...readThread(reqOwner, sessionId)]);
    const firstFailure = results.find((res): res is PromiseRejectedResult => res.status === "rejected");
    if (firstFailure) throw firstFailure.reason;
  }, [selectedSessionId, setWorkspaceState, readThread]);

  const ownMessagesReady = ownerMatches(messagesSlice.owner, activeOwner) && messagesSlice.status === "ready";
  const currentMessages = ownMessagesReady ? messagesSlice.value.messages : NO_MESSAGES;
  const currentAtLatest = ownMessagesReady ? messagesSlice.value.atLatest : true;

  const readPage = useCallback(async (before: number) => {
    const reqOwner = activeOwner;
    if (!reqOwner.sessionId || !mountedRef.current || !ownerMatches(activeOwnerRef.current, reqOwner)) return;
    // Jumping to latest can replace an older-page request, even before React renders the spinner.
    if (before !== -1 && pagingSeqRef.current) return;
    const seq = ++opSeqRef.current;
    pagingSeqRef.current = seq;
    setLoadingOlder(true);
    try {
      const page = await bridge.messagePage(reqOwner.sessionId, before, MESSAGE_PAGE_SIZE);
      if (!isCurrent(reqOwner, seq) || pagingSeqRef.current !== seq) return;
      if (before === -1) {
        commitMessages(reqOwner, seq, { messages: page.messages, atLatest: true });
        return;
      }
      setMessagesSlice((prev) => {
        if (!ownerMatches(prev.owner, reqOwner) || prev.status !== "ready" || seq < prev.seq
          || prev.value.messages[0]?.seq !== before) return prev;
        const merged = mergeMessages(page.messages, prev.value.messages);
        if (merged.length > MAX_LOADED_MESSAGES) {
          return { owner: reqOwner, status: "ready", value: { messages: merged.slice(0, MAX_LOADED_MESSAGES), atLatest: false }, seq };
        }
        // Prepending didn't change the tail. Don't fence out a pending recovery of the final reply.
        return { ...prev, value: { ...prev.value, messages: merged } };
      });
    } catch (err) {
      if (isCurrent(reqOwner, seq) && pagingSeqRef.current === seq) setError(String(err));
    } finally {
      if (isCurrent(reqOwner, seq)) finishPaging(seq);
    }
  }, [activeOwner, commitMessages, finishPaging, isCurrent, setError]);

  const loadOlder = useCallback(async () => {
    const before = currentMessages[0]?.seq;
    if (before > 0) await readPage(before);
  }, [currentMessages, readPage]);

  const jumpToLatest = useCallback(() => readPage(-1), [readPage]);

  const mergeNewest = useCallback((reqOwner: ThreadDomainOwner, seq: number, incoming: Message[]) => {
    if (!isCurrent(reqOwner, seq)) return;
    finishPaging(seq);
    setMessagesSlice((prev) => {
      if (ownerMatches(prev.owner, reqOwner) && seq < prev.seq) return prev;
      const base = ownerMatches(prev.owner, reqOwner) && prev.status === "ready" ? prev.value.messages : NO_MESSAGES;
      // A watch outage can span more than one page. Keep a single contiguous window so the
      // first visible row is always a valid cursor for recovering any missing history.
      const last = base.at(-1);
      const messages = !last || incoming[0]?.seq > last.seq + 1 ? incoming : mergeMessages(base, incoming);
      return {
        owner: reqOwner,
        status: "ready",
        value: { messages: messages.length > MAX_LOADED_MESSAGES ? messages.slice(-MAX_LOADED_MESSAGES) : messages, atLatest: true },
        seq,
      };
    });
  }, [finishPaging, isCurrent]);

  /** An answer became a row: only the rows are read. A read that fails is made up for by the run's next event. */
  const loadNewest = useCallback(() => {
    const reqOwner: ThreadDomainOwner = { ...activeOwnerRef.current };
    if (!reqOwner.sessionId || !currentAtLatest) return;
    const seq = ++opSeqRef.current;
    void bridge.messagePage(reqOwner.sessionId, -1, MESSAGE_PAGE_SIZE).then(
      (page) => mergeNewest(reqOwner, seq, page.messages),
      () => undefined,
    );
  }, [currentAtLatest, mergeNewest]);

  const refreshTail = useCallback(() => {
    const reqOwner = activeOwnerRef.current;
    if (!reqOwner.sessionId) return;
    loadNewest();
    if (external) return;
    const seq = ++opSeqRef.current;
    // Like the tail page, this is best-effort: a failed read leaves the last good state in place.
    void bridge.workflowSummary(reqOwner.sessionId).then(
      (value) => commitWorkflow(reqOwner, seq, value),
      () => undefined,
    );
  }, [commitWorkflow, external, loadNewest]);
  useEffect(() => {
    if (selectedSessionId) return onSessionInvalidated(selectedSessionId, refreshTail);
  }, [selectedSessionId, refreshTail]);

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
      (external && event.type === "session.message") ||
      event.type === "run.stopped" || event.type === "session.failed" ||
      event.type === "session.interrupted" ||
      event.type === "tool.end" ||
      event.type === "workflow.transition" ||
      event.type === "workflow.gate_waiting" ||
      event.type === "workflow.approved"
    ) {
      refreshTail();
    }
  }, [commitSubagents, external, failSubagents, readCheckpoints, refreshTail]);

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
