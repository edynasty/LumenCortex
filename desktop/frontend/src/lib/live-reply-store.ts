/*
 * The live answers of the threads on screen. The window has one set of followed threads
 * (`watchReplies` replaces it), while more than one view may show a thread, so the set is the union of
 * what the views follow. A stream that ends is opened again while its thread runs, less and less often.
 */
import type { ReplyNotice } from "../types";
import { applyReply, NO_REPLIES, settleReplies, type LiveAnswer, type LiveReplies } from "./live-reply";

/** At most this many threads are followed per window (desktop/app_events.go). */
const MAX_FOLLOWED = 8;
const FIRST_RETRY_MS = 1_000;
const LAST_RETRY_MS = 30_000;

export type ReplyPort = {
  /** Replaces the followed set. A thread that stays in it keeps its stream; one whose stream ended gets a new one. */
  watch: (generation: number, sessionIds: string[]) => Promise<void>;
  now: () => number;
};

/** Which answers there are, without their text: it changes only when an answer comes, lands or goes. */
export type AnswerOutline = Pick<LiveAnswer, "attempt" | "seq">;

type Thread = {
  generation: number;
  views: number;
  running: boolean;
  /** Its stream is gone and has to be asked for again. */
  closed: boolean;
  failures: number;
  retry?: ReturnType<typeof setTimeout>;
  replies: LiveReplies;
  outline: readonly AnswerOutline[];
};

const NO_OUTLINE: readonly AnswerOutline[] = [];

export function createLiveReplies(port: ReplyPort) {
  const threads = new Map<string, Thread>();
  const listeners = new Map<string, Set<() => void>>();
  let asked = "";
  let queued = false;

  function sync() {
    queued = false;
    for (const [id, thread] of threads) {
      if (thread.views > 0) continue;
      clearTimeout(thread.retry);
      threads.delete(id);
    }
    // The views of a project the window has left are on their way out; their threads are not this one's.
    const generation = Math.max(0, ...[...threads.values()].map((thread) => thread.generation));
    const ids = [...threads].filter(([, thread]) => thread.generation === generation).map(([id]) => id).slice(-MAX_FOLLOWED);
    const again = ids.some((id) => threads.get(id)?.closed);
    const set = ids.length ? `${generation}\n${[...ids].sort().join("\n")}` : "";
    if (set === asked && !again) return;
    asked = set;
    for (const id of ids) {
      const thread = threads.get(id)!;
      thread.closed = false;
      clearTimeout(thread.retry);
    }
    port.watch(generation, ids).catch(() => {
      for (const id of ids) apply({ sessionId: id, kind: "closed" });
    });
  }

  function requestSync() {
    if (queued) return;
    queued = true;
    // Views leave and arrive in one commit (a tab switch, StrictMode): only the outcome is asked for.
    queueMicrotask(sync);
  }

  function retryLater(thread: Thread) {
    clearTimeout(thread.retry);
    if (!thread.closed || !thread.running) return;
    const wait = Math.min(LAST_RETRY_MS, FIRST_RETRY_MS * 2 ** thread.failures);
    thread.failures += 1;
    thread.retry = setTimeout(requestSync, wait);
  }

  function update(id: string, thread: Thread, replies: LiveReplies) {
    if (replies === thread.replies) return;
    thread.replies = replies;
    const { answers } = replies;
    if (answers.length !== thread.outline.length || answers.some((answer, index) => (
      answer.attempt !== thread.outline[index].attempt || answer.seq !== thread.outline[index].seq
    ))) thread.outline = answers.map(({ attempt, seq }) => ({ attempt, seq }));
    listeners.get(id)?.forEach((listener) => listener());
  }

  function apply(notice: ReplyNotice) {
    const thread = threads.get(notice.sessionId);
    if (!thread) return;
    update(notice.sessionId, thread, applyReply(thread.replies, notice, port.now()));
    if (notice.kind === "append") thread.failures = 0;
    if (notice.kind !== "closed") return;
    thread.closed = true;
    retryLater(thread);
  }

  return {
    apply,

    /** A view shows the thread. The returned function ends that. */
    follow(generation: number, id: string): () => void {
      const known = threads.get(id);
      if (known && known.generation === generation) known.views += 1;
      else {
        clearTimeout(known?.retry);
        threads.set(id, { generation, views: 1, running: false, closed: false, failures: 0, replies: NO_REPLIES, outline: NO_OUTLINE });
      }
      const thread = threads.get(id)!;
      requestSync();
      let left = false;
      return () => {
        if (left) return;
        left = true;
        thread.views -= 1;
        requestSync();
      };
    },

    /** A stream is asked for again only while the thread runs, and at once when it starts to. */
    setRunning(id: string, running: boolean) {
      const thread = threads.get(id);
      if (!thread || thread.running === running) return;
      thread.running = running;
      thread.failures = 0;
      if (!running) clearTimeout(thread.retry);
      else if (thread.closed) requestSync();
    },

    /** The transcript holds every row up to `seq`: the answers that became one of them are drawn there now. */
    settle(id: string, seq: number) {
      const thread = threads.get(id);
      if (thread) update(id, thread, settleReplies(thread.replies, seq));
    },

    read: (id: string): LiveReplies => threads.get(id)?.replies ?? NO_REPLIES,
    outline: (id: string): readonly AnswerOutline[] => threads.get(id)?.outline ?? NO_OUTLINE,

    subscribe(id: string, listener: () => void): () => void {
      const set = listeners.get(id) ?? new Set();
      listeners.set(id, set.add(listener));
      return () => {
        set.delete(listener);
        if (!set.size && listeners.get(id) === set) listeners.delete(id);
      };
    },
  };
}
