/*
 * How a thread's messages become what a reader sees (Transcript): a message on its own, or the tool calls
 * between two messages as one work log. An assistant row that only calls tools is part of the log, and so
 * is what it thought before it did.
 */
import type { Message } from "../../types";
import { answered, callsOf, messagePayload, type WorkCall, type WorkItem } from "./work-log";

export type Entry =
  | { kind: "message"; message: Message }
  | {
    kind: "work";
    /** Its first row; the log keeps its identity while it grows. */
    seq: number;
    items: WorkItem[];
    /** Part of the turn the run works on: it stays open until the turn is over. */
    live: boolean;
  };

/** `ownRow` says that the thread draws a row itself (a task result). */
export function groupEntries(messages: readonly Message[], running: boolean, ownRow: (message: Message) => boolean = () => false): Entry[] {
  const entries: Entry[] = [];
  let work: Extract<Entry, { kind: "work" }> | undefined;
  // The calls of the newest assistant row that have no result yet: an id may repeat later.
  let open = new Map<string, WorkCall>();
  const add = (item: WorkItem, seq: number) => {
    if (!work) entries.push(work = { kind: "work", seq, items: [], live: false });
    work.items.push(item);
  };
  const standAlone = (message: Message) => {
    work = undefined;
    entries.push({ kind: "message", message });
  };

  for (const message of messages) {
    // Rows the Host kept back and rows the runtime wrote have their own notices.
    const payload = messagePayload(message.json);
    if (message.withheld || message.contentOmitted || payload.origin || ownRow(message)) {
      if (message.role === "tool" && typeof payload.tool_call_id === "string") open.delete(payload.tool_call_id);
      standAlone(message);
      continue;
    }
    if (message.role === "tool") {
      const id = typeof payload.tool_call_id === "string" ? payload.tool_call_id : "";
      const call = open.get(id);
      const done = answered(call, message);
      open.delete(id);
      const at = call && work ? work.items.indexOf(call) : -1;
      if (at >= 0) work!.items[at] = done;
      else add(done, message.seq);
      continue;
    }
    if (message.role !== "assistant") {
      standAlone(message);
      continue;
    }
    const calls = callsOf(message);
    open = new Map(calls.filter((call) => call.id).map((call) => [call.id, call]));
    const says = typeof payload.content === "string" && payload.content.trim() !== "";
    if (says || !calls.length) standAlone(message);
    else if (message.displayThought) add({ kind: "thought", key: `t${message.seq}`, seq: message.seq, text: message.displayThought }, message.seq);
    for (const call of calls) if (call.tool || call.target) add(call, message.seq);
  }

  if (!running) return entries;
  for (const entry of entries.slice(turnStart(entries))) if (entry.kind === "work") entry.live = true;
  // Only the newest row's calls can still be running.
  for (const call of open.values()) call.state = "running";
  return entries;
}

/** The first entry after what the user last said; rows the runtime wrote in the user's place do not count. */
function turnStart(entries: readonly Entry[]): number {
  return 1 + entries.findLastIndex((entry) => (
    entry.kind === "message" && entry.message.role === "user" && !messagePayload(entry.message.json).origin
  ));
}

/** The items of the logs after the user's last message: what this turn did. */
export function turnItems(entries: readonly Entry[]): WorkItem[] {
  return entries.slice(turnStart(entries)).flatMap((entry) => (entry.kind === "work" ? entry.items : []));
}
