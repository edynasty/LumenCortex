/*
 * The live answers of the threads this window shows (lib/live-reply-store.ts) for its components. A
 * piece of text re-renders only the answer it belongs to; the transcript hears of an answer that comes,
 * lands or goes.
 */
import { useCallback, useEffect, useSyncExternalStore } from "react";
import { bridge, onReply } from "../../lib/bridge";
import type { LiveAnswer, LiveReplies } from "../../lib/live-reply";
import { createLiveReplies, type AnswerOutline } from "../../lib/live-reply-store";

const live = createLiveReplies({
  watch: (generation, sessionIds) => bridge.watchReplies(generation, sessionIds),
  now: () => performance.now(),
});

let views = 0;
let stopListening: (() => void) | undefined;

function follow(generation: number, sessionId: string): () => void {
  if (views === 0) stopListening = onReply(live.apply);
  views += 1;
  const leave = live.follow(generation, sessionId);
  return () => {
    leave();
    views -= 1;
    if (views === 0) stopListening?.();
  };
}

/** Follows the thread while `sessionId` is not empty, and loads an answer's row as soon as there is one. */
export function useFollowReply({ sessionId, generation, running, loadedThrough, loadRows }: {
  sessionId: string;
  generation: number;
  running: boolean;
  /** The last row of the loaded transcript, when it shows the latest ones. */
  loadedThrough: number | undefined;
  loadRows: () => void;
}) {
  useEffect(() => (sessionId ? follow(generation, sessionId) : undefined), [sessionId, generation]);
  useEffect(() => {
    if (sessionId) live.setRunning(sessionId, running);
  }, [sessionId, generation, running]);
  const storedAt = useSyncExternalStore(
    useCallback((listener) => live.subscribe(sessionId, listener), [sessionId]),
    () => live.read(sessionId).storedThrough,
  );
  useEffect(() => {
    if (loadedThrough === undefined || storedAt < 0) return;
    if (storedAt > loadedThrough) loadRows();
    else live.settle(sessionId, loadedThrough);
  }, [sessionId, storedAt, loadedThrough, loadRows]);
}

/** The thread's answers that are not in the transcript yet, oldest first, without their text. */
export function useAnswerOutline(sessionId: string): readonly AnswerOutline[] {
  return useSyncExternalStore(
    useCallback((listener) => live.subscribe(sessionId, listener), [sessionId]),
    () => live.outline(sessionId),
  );
}

/** One live answer as it grows; undefined once it is a row, or withdrawn. */
export function useLiveAnswer(sessionId: string, attempt: number | undefined): LiveAnswer | undefined {
  return useSyncExternalStore(
    useCallback((listener) => (attempt === undefined ? () => undefined : live.subscribe(sessionId, listener)), [sessionId, attempt]),
    () => (attempt === undefined ? undefined : live.read(sessionId).answers.find((answer) => answer.attempt === attempt)),
  );
}

export function readReplies(sessionId: string): LiveReplies {
  return live.read(sessionId);
}
