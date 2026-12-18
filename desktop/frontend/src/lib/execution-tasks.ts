import type { Delegation, Message, StopOutcome, SubagentNode, TaskResult, ThreadTask } from "../types";
import { phaseFolder, sessionPhase } from "./session-phase";
import { fill } from "./i18n/fill";

// How a task card presents an execution task (ADR-0006 D4). Task State says whether the task was
// proposed or started; the child's run status comes from SubagentTree. A run that ended "completed"
// is "finished": the objective is not done until the user reviews it.
export type TaskPhase =
  | "proposed"
  | "starting"
  | "running"
  | "running_elsewhere"
  | "waiting_gate"
  | "interrupted"
  | "failed"
  | "finished"
  | "unknown";

export function findNode(nodes: SubagentNode[], sessionId: string): SubagentNode | undefined {
  for (const node of nodes) {
    if (node.sessionId === sessionId) return node;
    const child = node.children ? findNode(node.children, sessionId) : undefined;
    if (child) return child;
  }
  return undefined;
}

export function taskPhase(task: ThreadTask, node: SubagentNode | undefined): TaskPhase {
  if (task.state === "proposed") return "proposed";
  if (!node) return "unknown";
  if (node.active) return "running";
  switch (node.status) {
    case "created": return "starting";
    // Durably running but not run by this process: another process owns it.
    case "running": return "running_elsewhere";
    case "waiting_gate": return "waiting_gate";
    case "interrupted": return "interrupted";
    case "failed": return "failed";
    case "completed": return "finished";
    default: return "unknown";
  }
}

/**
 * The order of a thread's task cards (module-2-agents DESIGN §6): newest first, except that the tasks
 * whose child needs you (stopped at a gate, failed, interrupted; DESIGN §2) come before all the others,
 * so one stuck task is not buried under the ones still running.
 */
export function tasksInOrder(tasks: readonly ThreadTask[], nodes: SubagentNode[]): ThreadTask[] {
  const needsYou = (task: ThreadTask) => {
    const node = task.sessionId ? findNode(nodes, task.sessionId) : undefined;
    return node !== undefined && phaseFolder(sessionPhase(node.status, node.active)) === "attention";
  };
  const newestFirst = [...tasks].reverse();
  return [...newestFirst.filter(needsYou), ...newestFirst.filter((task) => !needsYou(task))];
}

// The nodes of a subtree this process runs, and those that run in another process, which
// CancelSubtree cannot reach.
export function runningNodes(nodes: SubagentNode[]): { here: SubagentNode[]; elsewhere: SubagentNode[] } {
  const here: SubagentNode[] = [];
  const elsewhere: SubagentNode[] = [];
  const walk = (list: SubagentNode[]) => {
    for (const node of list) {
      if (node.active) here.push(node);
      else if (node.status === "running") elsewhere.push(node);
      if (node.children) walk(node.children);
    }
  };
  walk(nodes);
  return { here, elsewhere };
}

function payloadOf(message: Message): Record<string, unknown> | null {
  let value = message.json;
  if (typeof value === "string") {
    try {
      value = JSON.parse(value);
    } catch {
      return null;
    }
  }
  return value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : null;
}

// Core's TaskResultHeader: the first line of every task result row.
const TASK_RESULT_HEADER = "[runtime] An execution task of this thread reached a terminal state. This reports its recorded state; it is not a user message.";

// A task result row is Core's header line, a newline, then the TaskResult JSON. Core 1ef291d writes a
// first notification as origin runtime_notice and a redelivery as task_result (runtime/tasks.go); a
// runtime notice is a task result only when it starts with the header, as Core's own projection decides.
export function taskResultOf(message: Message): TaskResult | null {
  const payload = payloadOf(message);
  if (!payload || typeof payload.content !== "string") return null;
  const isTaskResult = payload.origin === "task_result"
    || (payload.origin === "runtime_notice" && payload.content.startsWith(TASK_RESULT_HEADER + "\n"));
  if (!isTaskResult) return null;
  const newline = payload.content.indexOf("\n");
  if (newline < 0) return null;
  try {
    const result = JSON.parse(payload.content.slice(newline + 1)) as TaskResult;
    return result && typeof result.sessionId === "string" ? result : null;
  } catch {
    return null;
  }
}

// The newest delivered result of each child among the loaded messages.
export function latestTaskResults(messages: Message[]): Map<string, TaskResult> {
  const out = new Map<string, TaskResult>();
  for (const message of messages) {
    const result = taskResultOf(message);
    if (result) out.set(result.sessionId, result);
  }
  return out;
}

export type Verification = "passed" | "failed" | "pending" | "none" | "error";

// Verification from the result's required checks at the worktree's state when it was delivered.
export function verification(result: TaskResult): Verification {
  if (result.checksError) return "error";
  const required = (result.checks ?? []).filter((check) => check.required);
  if (required.length === 0) return "none";
  if (required.every((check) => check.satisfied)) return "passed";
  if (required.some((check) => check.status === "failed")) return "failed";
  return "pending";
}

export function delegationOf(value: unknown): Delegation {
  return value === "propose" || value === "isolated" ? value : "none";
}

/** The copy a subtree Stop's notice is made of (app-copy `taskStop*`). */
export type StopNoticeCopy = {
  taskStopElsewhere: string;
  taskStopNone: string;
  taskStopTruncated: string;
  taskStopChanged: string;
  taskStopUnknown: string;
};

/**
 * The notice for Core's answer to a subtree Stop, or null when every run was asked to stop and nothing
 * else needs saying (the re-read state shows when they end). A request is never called a stop; a
 * truncated list, a run in another process, a changed run and an unknown state each say so.
 */
export function stopOutcomeNotice(copy: StopNoticeCopy, outcome: StopOutcome): { tone: "info" | "danger"; text: string } | null {
  const count = (text: string, n: number) => fill(text, { count: n });
  const parts: string[] = [];
  if (outcome.truncated) parts.push(copy.taskStopTruncated);
  if (outcome.elsewhere.length) parts.push(count(copy.taskStopElsewhere, outcome.elsewhere.length));
  if (outcome.changed.length) parts.push(count(copy.taskStopChanged, outcome.changed.length));
  if (outcome.unknown.length) parts.push(count(copy.taskStopUnknown, outcome.unknown.length));
  if (!parts.length && !outcome.requested.length) parts.push(copy.taskStopNone);
  if (!parts.length) return null;
  return { tone: outcome.truncated || outcome.unknown.length ? "danger" : "info", text: parts.join(" ") };
}
