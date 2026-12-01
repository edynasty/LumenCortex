/*
 * How a thread's messages become rows (ThreadWorkspace): a message on its own, or a run of tool calls
 * folded into one work group.
 */
import type { ReactNode } from "react";
import type { Message } from "../../types";

export type Entry = { kind: "message"; message: Message } | { kind: "work"; messages: Message[]; live: boolean };

function messageOrigin(message: Message): string {
  const value = message.json;
  if (value && typeof value === "object" && !Array.isArray(value)) {
    const origin = (value as Record<string, unknown>).origin;
    if (typeof origin === "string") return origin;
  }
  return "";
}

// Consecutive tool calls without an origin fold into one work group. The group that ends the
// transcript while the run is live stays open and carries the running indicator.
export function groupEntries(messages: Message[], running: boolean, overrides: Map<Message, ReactNode>): Entry[] {
  const entries: Entry[] = [];
  let work: Message[] = [];
  const flush = (live: boolean) => {
    if (work.length) entries.push({ kind: "work", messages: work, live });
    work = [];
  };
  for (const message of messages) {
    const isWork = message.role === "tool" && !messageOrigin(message) && !overrides.has(message);
    if (isWork) {
      work.push(message);
      continue;
    }
    flush(false);
    entries.push({ kind: "message", message });
  }
  flush(running);
  return entries;
}
