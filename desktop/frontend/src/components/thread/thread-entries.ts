/*
 * How a thread's messages become rows (ThreadWorkspace): a message on its own, or a run of tool calls
 * folded into one work group.
 */
import type { ReactNode } from "react";
import type { Message } from "../../types";

/** A message's JSON as an object: a JSON string is parsed, plain text becomes its content. */
export function messagePayload(value: unknown): Record<string, unknown> {
  if (value && typeof value === "object" && !Array.isArray(value)) return value as Record<string, unknown>;
  if (typeof value === "string") {
    try {
      const parsed = JSON.parse(value);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) return parsed as Record<string, unknown>;
    } catch {
      return { content: value };
    }
  }
  return {};
}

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
    // A row the Host did not carry (too large) shows on its own line, not as an empty call in a group.
    const isWork = message.role === "tool" && !message.contentOmitted && !messageOrigin(message) && !overrides.has(message);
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
