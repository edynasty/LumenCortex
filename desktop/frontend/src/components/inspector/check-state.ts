import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { CheckInfo } from "../../types";

export type CheckStateLabels = Pick<
  AppCopy,
  | "checksNeverRun"
  | "checksSatisfied"
  | "checksStale"
  | "checksStatusPassed"
  | "checksStatusFailed"
  | "checksStatusError"
  | "checksByRuntime"
  | "checksByHuman"
>;

/** passed: satisfied at the current fingerprint; failed / error: the newest result did not pass; pending: never run, or passed at an earlier state. */
export type CheckTone = "passed" | "failed" | "error" | "pending";

export function checkStatusLabel(labels: CheckStateLabels, status: string): string {
  if (status === "passed") return labels.checksStatusPassed;
  if (status === "failed") return labels.checksStatusFailed;
  if (status === "error") return labels.checksStatusError;
  return status;
}

export function checkProvenanceLabel(labels: CheckStateLabels, provenance: string): string {
  if (provenance === "runtime") return labels.checksByRuntime;
  if (provenance.startsWith("human:")) return fill(labels.checksByHuman, { actor: provenance.slice("human:".length) });
  return provenance;
}

export function checkTime(at: string): string {
  const date = new Date(at);
  return Number.isNaN(date.getTime()) ? at : date.toLocaleString();
}

/**
 * One check as the Checks tab and the delivery checklist say it: Core's verdict at the current
 * fingerprint, who decided it, or the newest result when nothing satisfies it. A check is satisfied only
 * through a runtime or human result at the current state, never because a command the agent ran exited 0.
 */
export function checkState(check: CheckInfo, labels: CheckStateLabels): { tone: CheckTone; detail: string } {
  const { satisfied, deciding, newest } = check;
  if (satisfied) {
    return { tone: "passed", detail: deciding ? `${labels.checksSatisfied} · ${checkProvenanceLabel(labels, deciding.provenance)}` : labels.checksSatisfied };
  }
  if (newest?.status === "passed") return { tone: "pending", detail: labels.checksStale };
  if (newest) return { tone: newest.status === "error" ? "error" : "failed", detail: `${checkStatusLabel(labels, newest.status)} · ${checkTime(newest.at)}` };
  return { tone: "pending", detail: labels.checksNeverRun };
}
