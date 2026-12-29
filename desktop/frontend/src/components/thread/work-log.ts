/*
 * What a run of tool calls did, as the work log shows it: one item per call, paired with its result, and
 * a one-line summary. The call's name and target come from the assistant row, its outcome from the tool
 * row (desktop/internal/backend/messages.go). An older host leaves some of them out; then a target or an
 * exit code is read from the output, if there is one.
 */
import type { Message } from "../../types";
import { toolKind, type ToolKind } from "../../lib/tool-verbs";

export type CallState = "running" | "ok" | "failed" | "background" | "none";

export type WorkCall = {
  kind: "call";
  key: string;
  id: string;
  tool: string;
  target: string;
  moreTargets: number;
  state: CallState;
  exitCode?: number;
  durationMs?: number;
  arguments: string;
  output: string;
  /** What a failure said for itself, when the output names it. */
  error: string;
  /** The assistant row that made it: calls of one row ran side by side. */
  step: number;
};
export type WorkThought = { kind: "thought"; key: string; seq: number; text: string };
export type WorkItem = WorkCall | WorkThought;

const text = (value: unknown) => (typeof value === "string" ? value : "");
const number = (value: unknown) => (typeof value === "number" ? value : undefined);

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

function asText(value: unknown): string {
  if (typeof value === "string") return value === "{}" ? "" : value;
  if (!value || typeof value !== "object" || !Object.keys(value).length) return "";
  return JSON.stringify(value, null, 2);
}

/** The calls an assistant row makes, none of them answered yet. */
export function callsOf(message: Message): WorkCall[] {
  const calls = messagePayload(message.json).tool_calls;
  return (Array.isArray(calls) ? calls : []).map((entry, index) => {
    const call = messagePayload(entry);
    const made = messagePayload(call.function);
    const args = call.arguments ?? made.arguments;
    const input = messagePayload(args);
    return {
      kind: "call", key: `${message.seq}-${index}`, id: text(call.id), tool: text(made.name) || text(call.name), step: message.seq,
      target: text(call.target) || text(input.command) || text(input.path), moreTargets: number(call.moreTargets) ?? 0,
      state: "none", arguments: asText(args), output: "", error: "",
    };
  });
}

/** The call with its result: the row `message` answers it, or stands alone when its call is not known. */
export function answered(call: WorkCall | undefined, message: Message): WorkCall {
  const row = messagePayload(message.json);
  const output = text(row.content);
  const said = messagePayload(output);
  const exitCode = number(row.exitCode) ?? number(said.exitCode);
  const error = text(said.error);
  const outcome = text(row.outcome);
  const failed = outcome ? outcome === "failed" : Boolean(error) || Boolean(exitCode) || said.ok === false;
  const base = call ?? {
    kind: "call", key: `${message.seq}`, id: text(row.tool_call_id), tool: "", target: "", moreTargets: 0, state: "none",
    arguments: "", output: "", error: "", step: message.seq,
  } satisfies WorkCall;
  return {
    ...base,
    tool: text(row.name) || base.tool || base.id,
    // The runtime ran something else than what was asked for (a hook replaced the arguments).
    target: text(said.path) || text(said.command) || base.target || (call ? "" : firstLine(output)),
    state: outcome === "background" ? "background" : failed ? "failed" : "ok",
    exitCode, durationMs: number(row.durationMs), output, error,
  };
}

function firstLine(value: string): string {
  return value.trimStart().split("\n", 1)[0].slice(0, 200);
}

export type WorkSummary = {
  /** In the order the kinds first occurred. */
  did: { kind: ToolKind; count: number }[];
  failed: number;
  /** How long the tools took: calls of one step ran side by side. Absent when no call says. */
  ms?: number;
};

const BY_TARGET = new Set<ToolKind>(["read", "list", "edit", "create", "remove"]);
const NAMED = new Set<ToolKind>([...BY_TARGET, "search", "run", "test", "delegate", "browse"]);

export function summarize(items: readonly WorkItem[]): WorkSummary {
  const kinds = new Map<ToolKind, Set<string>>();
  const steps = new Map<number, number>();
  let failed = 0;
  for (const item of items) {
    if (item.kind !== "call") continue;
    const own = toolKind(item.tool);
    const kind = NAMED.has(own) ? own : "call";
    const seen = kinds.get(kind) ?? new Set();
    kinds.set(kind, seen.add(BY_TARGET.has(kind) && item.target ? item.target : item.key));
    if (item.state === "failed") failed += 1;
    if (item.durationMs !== undefined) steps.set(item.step, Math.max(steps.get(item.step) ?? 0, item.durationMs));
  }
  return {
    did: [...kinds].map(([kind, seen]) => ({ kind, count: seen.size })),
    failed,
    ms: steps.size ? [...steps.values()].reduce((sum, ms) => sum + ms, 0) : undefined,
  };
}

const CHANGES = new Set<ToolKind>(["edit", "create", "remove"]);

/** How many files the calls changed, as far as they name them. */
export function changedFiles(items: readonly WorkItem[]): number {
  const files = new Set<string>();
  let others = 0;
  for (const item of items) {
    if (item.kind !== "call" || item.state !== "ok" || !CHANGES.has(toolKind(item.tool)) || !item.target) continue;
    files.add(item.target);
    // Calls may name the same other files again; counting the widest call never counts one twice.
    others = Math.max(others, item.moreTargets);
  }
  return files.size + others;
}
