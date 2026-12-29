/*
 * The answers a thread's run is writing, as the reply stream tells them (hostapi/reply_v111.go). Pure:
 * notices go in, the answers to draw come out. Display only: text and thought live in memory while the
 * thread is on screen; the transcript row is the record and takes an answer's place once it is loaded.
 */
import type { ReplyNotice } from "../types";

export type LiveAnswer = {
  attempt: number;
  text: string;
  thought: string;
  /** The live copy reached its bound; the row has the rest. */
  truncated: boolean;
  /** The tool call the model is writing, and how much of its arguments arrived. */
  tool: string;
  toolBytes: number;
  /** How long it thought before it wrote; absent while it thinks, and when its start was not seen. */
  thoughtMs?: number;
  thoughtSince?: number;
  /** What was already written when the thread was opened: shown at once, not written out again. */
  caughtUp: number;
  /** The transcript row it became. It is drawn from here until that row is loaded. */
  seq?: number;
};

/** What is kept of an answer once it is a row: which one it was, so the row goes on where it stood. */
export type LandedAnswer = Pick<LiveAnswer, "attempt" | "thoughtMs"> & { seq: number };

export type LiveReplies = {
  /** Between the stream's `open` and its `closed`; without it no notice applies. */
  openedAt?: number;
  /** Stored answers that wait for their rows, then the one being written. */
  answers: readonly LiveAnswer[];
  landed: readonly LandedAnswer[];
  /** The newest row the stream told of; also of an answer that only calls tools and had nothing to show. */
  storedThrough: number;
};

export const NO_REPLIES: LiveReplies = { answers: [], landed: [], storedThrough: -1 };

/** An answer that is there this soon after the stream opened was being written before it. */
const CAUGHT_UP_MS = 150;

const stored = (answer: LiveAnswer) => answer.seq !== undefined;

export function applyReply(state: LiveReplies, notice: ReplyNotice, now: number): LiveReplies {
  // A stored answer is a row whatever happens to the stream, so only the unfinished one goes with it.
  if (notice.kind === "open") return { ...state, openedAt: now, answers: state.answers.filter(stored) };
  if (state.openedAt === undefined) return state;
  if (notice.kind === "closed") return { ...state, openedAt: undefined, answers: state.answers.filter(stored) };

  const attempt = notice.attempt ?? 0;
  if (notice.kind === "reset") {
    const answers = state.answers.filter((answer) => stored(answer) || answer.attempt !== attempt);
    return answers.length === state.answers.length ? state : { ...state, answers };
  }
  const known = state.answers.find((answer) => answer.attempt === attempt);
  if (notice.kind === "stored") {
    if (notice.seq === undefined || (known && stored(known))) return state;
    const storedThrough = Math.max(state.storedThrough, notice.seq);
    if (!known) return storedThrough === state.storedThrough ? state : { ...state, storedThrough };
    const done = { ...endThought(known, now), seq: notice.seq };
    return {
      ...state,
      storedThrough,
      answers: state.answers.map((answer) => (answer === known ? done : answer)),
      landed: [...state.landed, { seq: notice.seq, attempt, thoughtMs: done.thoughtMs }],
    };
  }
  if (known && stored(known)) return state;

  const text = notice.text ?? "";
  const thought = notice.thought ?? "";
  const late = now - state.openedAt < CAUGHT_UP_MS;
  let next: LiveAnswer = known ?? {
    attempt, text: "", thought: "", truncated: false, tool: "", toolBytes: 0, caughtUp: 0,
  };
  if (thought && !next.thought && !late) next = { ...next, thoughtSince: now };
  next = {
    ...next, text: next.text + text, thought: next.thought + thought,
    truncated: Boolean(notice.truncated), tool: notice.tool ?? "", toolBytes: notice.toolBytes ?? 0,
  };
  if (late) next = { ...next, caughtUp: next.text.length };
  if (text || next.tool) next = endThought(next, now);
  return { ...state, answers: [...state.answers.filter(stored), next] };
}

function endThought(answer: LiveAnswer, now: number): LiveAnswer {
  if (answer.thoughtSince === undefined || answer.thoughtMs !== undefined) return answer;
  return { ...answer, thoughtMs: now - answer.thoughtSince };
}

/** Lets go of the answers whose rows are loaded: the transcript draws them from now on. */
export function settleReplies(state: LiveReplies, loadedThrough: number): LiveReplies {
  const answers = state.answers.filter((answer) => answer.seq === undefined || answer.seq > loadedThrough);
  return answers.length === state.answers.length ? state : { ...state, answers };
}
