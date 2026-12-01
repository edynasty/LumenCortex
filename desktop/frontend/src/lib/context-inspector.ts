/*
 * What the Inspector's Context page shows of Core's context graph (GetContextGraph; DT-02b,
 * COGNITIVE_WORKSPACE_DESIGN.md §5): the nodes in groups, Core's enum words in the user's language, and
 * whether the snapshot is behind the run. Pure functions over Core's projection; nothing is derived that
 * Core did not report, and a word this build does not know is shown as Core wrote it.
 */
import type { AppCopy } from "./i18n/app-copy";
import type { ContextGraphView, ContextNode } from "./context-evidence-types";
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

export type GraphReadError = "changed" | "unsupported" | "other";

/** What a failed GetContextGraph read means for the page. */
export function graphReadError(cause: unknown): GraphReadError {
  const text = String(cause);
  if (text.includes("context changed during projection")) return "changed";
  // An older host has no GetContextGraph binding: the Wails call is not a function.
  if (/GetContextGraph is not a function|is not a function|unknown method/i.test(text)) return "unsupported";
  return "other";
}
