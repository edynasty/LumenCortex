/*
 * The newest message each thread has shown in this window. A thread's view remounts on every tab
 * switch and loads its messages from Core again, so "already there when the thread was drawn" cannot
 * come from the view's own state: what this window showed before stays still when it comes back, what
 * arrives afterwards rises in (motion spec §3.3). The Agents tab and the IDE's Agent panel share it.
 * Bounded: past LIMIT threads the one shown longest ago is forgotten, and its history rises in once more.
 */
import { useEffect, useState } from "react";

const LIMIT = 200;
const drawn = new Map<string, number>();

export function drawnThrough(sessionId: string): number {
  return drawn.get(sessionId) ?? -1;
}

export function markDrawn(sessionId: string, seq: number) {
  if (seq <= drawnThrough(sessionId)) return;
  drawn.delete(sessionId);
  drawn.set(sessionId, seq);
  if (drawn.size > LIMIT) drawn.delete(drawn.keys().next().value as string);
}

/**
 * The last message of the thread that was already drawn when its view was: messages up to it are
 * history and stay still. Read when the thread is first drawn here, then kept, so a message that
 * arrives now still rises in; the newest message shown is recorded as it is drawn.
 */
export function useSettledThrough(sessionId: string, lastSeq: number | undefined): number {
  const [settled, setSettled] = useState(() => ({ id: sessionId, through: drawnThrough(sessionId) }));
  if (settled.id !== sessionId) setSettled({ id: sessionId, through: drawnThrough(sessionId) });
  useEffect(() => {
    if (lastSeq !== undefined) markDrawn(sessionId, lastSeq);
  }, [sessionId, lastSeq]);
  return settled.id === sessionId ? settled.through : drawnThrough(sessionId);
}
