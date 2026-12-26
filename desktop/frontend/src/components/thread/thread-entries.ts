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

/**
 * The commands of a message's bash calls, by call id. A result does not repeat the command its call
 * already shows; it carries one only when the runtime ran something else (a hook replaced the arguments).
 */
function callCommands(message: Message): ReadonlyMap<string, string> {
  const commands = new Map<string, string>();
  if (message.withheld || message.contentOmitted) return commands;
  const calls = messagePayload(message.json).tool_calls;
  for (const call of Array.isArray(calls) ? calls : []) {
    const { id, arguments: args } = messagePayload(call);
    const { command } = messagePayload(args);
    if (typeof id === "string" && typeof command === "string") commands.set(id, command);
  }
  return commands;
}

export type Entry =
  | { kind: "message"; message: Message }
  | { kind: "work"; messages: Message[]; commands: ReadonlyMap<string, string>; live: boolean };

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
  let commands: ReadonlyMap<string, string> = new Map(); // of the newest assistant message: ids may repeat later
  let work: Message[] = [];
  const flush = (live: boolean) => {
    if (work.length) entries.push({ kind: "work", messages: work, commands, live });
    work = [];
  };
  for (const message of messages) {
    // A public tool identity is work even without output. Fenced, oversized and runtime
    // rows have their own notices and must not be paired with a command.
    const isWork = message.role === "tool" && !message.withheld && !message.contentOmitted && !messageOrigin(message) && !overrides.has(message);
    if (isWork) {
      work.push(message);
      continue;
    }
    flush(false);
    if (message.role === "assistant") commands = callCommands(message);
    entries.push({ kind: "message", message });
  }
  flush(running);
  return entries;
}
