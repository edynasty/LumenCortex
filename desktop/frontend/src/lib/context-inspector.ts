/*
 * What the Inspector's Context page shows of Core's context graph (GetContextGraph; DT-02b,
 * COGNITIVE_WORKSPACE_DESIGN.md §5): the nodes in groups, Core's enum words in the user's language, and
 * whether the snapshot is behind the run. Pure functions over Core's projection; nothing is derived that
 * Core did not report, and a word this build does not know is shown as Core wrote it.
 */
import type { AppCopy } from "./i18n/app-copy";
import type { AttentionItem, ContextGraphView, ContextNode } from "./context-evidence-types";
import type { RuntimeEvent } from "../types";

export type ContextGroup = "experience" | "sources" | "execution" | "other";

/** Which group a node is shown in. The session root is the graph's anchor, not a source. */
export function nodeGroup(kind: string): ContextGroup | undefined {
  switch (kind) {
    case "session":
      return undefined;
    case "experience":
      return "experience";
    case "reference":
    case "note":
      return "sources";
    case "tool":
    case "worker":
    case "verification":
    case "delivery":
    case "workflow":
      return "execution";
    default:
      return "other";
  }
}

export function groupNodes(nodes: readonly ContextNode[]): Record<ContextGroup, ContextNode[]> {
  const groups: Record<ContextGroup, ContextNode[]> = { experience: [], sources: [], execution: [], other: [] };
  for (const node of nodes) {
    const group = nodeGroup(node.kind);
    if (group) groups[group].push(node);
  }
  return groups;
}

type CopyKey = keyof AppCopy;

// Core's words (runtime/context_graph.go, knowledge.Experience.ConditionalConfidence) and their copy.
const WORDS: Record<string, CopyKey> = {
  // validation
  record_checked: "ctxRecordChecked",
  unverified: "ctxUnverified",
  conditional: "ctxConditional",
  contested: "ctxContested",
  // freshness
  current: "ctxCurrent",
  stale: "ctxStale",
  historical: "ctxHistorical",
  requires_condition_check: "ctxRequiresConditionCheck",
  unknown: "ctxFreshnessUnknown",
  // attention reasons
  experience_counterexample: "ctxExperienceCounterexample",
  experience_condition_check: "ctxExperienceConditionCheck",
  unresolved_verification: "ctxUnresolvedVerification",
  unresolved_delivery: "ctxUnresolvedDelivery",
  recent_tool_failure: "ctxRecentToolFailure",
  selected_reference: "ctxSelectedReference",
  worker_result: "ctxWorkerResult",
  workflow_constraint: "ctxWorkflowConstraint",
};

/** Core's word in the user's language, or `undefined` for a word this build does not know. */
export function contextWord(value: string, labels: AppCopy): string | undefined {
  const key = WORDS[value];
  return key ? String(labels[key]) : undefined;
}

/** How an attention item or a node is toned: a counterexample or a stale check is a warning. */
export function contextTone(reason: string, freshness: string): "bad" | "warn" | "neutral" {
  if (reason === "experience_counterexample" || reason === "unresolved_verification" || reason === "unresolved_delivery" || reason === "recent_tool_failure") return "bad";
  if (freshness === "stale" || reason === "experience_condition_check") return "warn";
  return "neutral";
}

/**
 * The snapshot is behind the run: the window has an event of this session newer than the moment Core
 * projected the graph. A missing or unparseable time says nothing.
 */
export function graphBehind(graph: ContextGraphView | undefined, events: readonly RuntimeEvent[], sessionId: string): boolean {
  const captured = graph ? Date.parse(graph.capturedAt) : NaN;
  if (Number.isNaN(captured)) return false;
  for (let index = events.length - 1; index >= 0; index -= 1) {
    const event = events[index];
    if (event.sessionId !== sessionId) continue;
    const at = Date.parse(event.at);
    if (!Number.isNaN(at) && at > captured) return true;
  }
  return false;
}

/**
 * Core's projection raced a change to the session: a refresh shows it. Every other failed read goes to
 * the area's error banner (RegionErrorBanner), which also tells a Core without the graph apart.
 */
export function graphRaced(cause: unknown): boolean {
  return String(cause).includes("context changed during projection");
}

/** What a whisper on the thread says (CP-F08, INN-01): the most pressing kind first, with how many. */
export type ContextWhisperKind = "counterexample" | "stale" | "condition";
export type ContextWhisper = { kind: ContextWhisperKind; count: number; nodeId: string; total: number };

function whisperKind(item: AttentionItem): ContextWhisperKind | undefined {
  if (item.reason === "experience_counterexample") return "counterexample";
  if (item.freshness === "stale") return "stale";
  if (item.reason === "experience_condition_check") return "condition";
  return undefined;
}

const TONE_RANK = { bad: 1, warn: 2, neutral: 3 } as const;

function attentionRank(item: AttentionItem): number {
  return item.reason === "experience_counterexample" ? 0 : TONE_RANK[contextTone(item.reason, item.freshness)];
}

/**
 * Core's attention list with each node once (CP-F08): Core can name a node for several reasons, and the
 * node is shown and counted for its most pressing one — a counterexample, then a bad, a warning, a plain
 * reason; the first of equals. Nodes keep the order of their first entry.
 */
export function dedupeAttention(items: readonly AttentionItem[]): AttentionItem[] {
  const kept = new Map<string, AttentionItem>();
  for (const item of items) {
    const held = kept.get(item.nodeId);
    if (!held || attentionRank(item) < attentionRank(held)) kept.set(item.nodeId, item);
  }
  return [...kept.values()];
}

const WHISPER_ORDER: readonly ContextWhisperKind[] = ["counterexample", "stale", "condition"];

/**
 * The one whisper the thread shows for Core's attention list, or none. Only an experience
 * counterexample, stale evidence or an experience that needs its conditions checked whisper; every
 * other attention item (selected references, worker results, open checks) has its own surface.
 */
export function contextWhisper(graph: ContextGraphView | undefined): ContextWhisper | undefined {
  if (!graph) return undefined;
  const found = new Map<ContextWhisperKind, AttentionItem[]>();
  for (const item of dedupeAttention(graph.attention)) {
    const kind = whisperKind(item);
    if (kind) found.set(kind, [...(found.get(kind) ?? []), item]);
  }
  const total = [...found.values()].reduce((sum, items) => sum + items.length, 0);
  for (const kind of WHISPER_ORDER) {
    const items = found.get(kind);
    if (items?.length) return { kind, count: items.length, nodeId: items[0].nodeId, total };
  }
  return undefined;
}

/**
 * What a node's sourceRef names (CP-F08 §6.4), from the node's kind and Core's ref forms
 * (runtime/context_graph.go). Only a path reference the user or agent attached is a file, and only when
 * it stays inside the checkout (relative, no `..`); anything else is never treated as a path.
 */
export type SourceKind = "file" | "record" | "memory" | "session" | "unknown";

export function sourceKind(node: Pick<ContextNode, "kind" | "summary" | "sourceRef">): SourceKind {
  const ref = node.sourceRef;
  if (node.kind === "reference") {
    if (node.summary === `path: ${ref}` && insideCheckout(ref)) return "file";
    if (node.summary === `thread: ${ref}`) return "session";
    return "unknown";
  }
  if (ref.startsWith("cognition:")) return "memory";
  if (ref.startsWith("session:")) return "session";
  if (ref.startsWith("task_state:") || ref.startsWith("event:") || ref.startsWith("message:") || ref.startsWith("note:")) return "record";
  return "unknown";
}

function insideCheckout(path: string): boolean {
  return path !== "" && !path.startsWith("/") && !/^[A-Za-z]:/.test(path) && !path.split("/").includes("..");
}

const SOURCE_WORDS: Record<SourceKind, CopyKey> = {
  file: "ctxSourceFile",
  record: "ctxSourceRecord",
  memory: "ctxSourceMemory",
  session: "ctxSourceSession",
  unknown: "ctxSourceUnknown",
};

export function sourceWord(kind: SourceKind, labels: AppCopy): string {
  return String(labels[SOURCE_WORDS[kind]]);
}
