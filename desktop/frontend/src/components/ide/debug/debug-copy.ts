/*
 * The words of program debugging (module-4-debug DESIGN §3.4–§3.8): a debug session's state, why it
 * stopped, who controls it, what Core did on a stop, and Core's refusals in plain language. A word
 * this build does not know is Core's own.
 */
import type { AppCopy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugSession } from "../../../lib/program-debug-types";
import { fill } from "../../../lib/i18n/fill";

export function stateWord(state: string, labels: AppCopy): string {
  switch (state) {
    case "starting": return labels.rdStateStarting;
    case "prepared": return labels.rdStatePrepared;
    case "configuring": return labels.rdStateConfiguring;
    case "running": return labels.rdStateRunning;
    case "stopped": return labels.rdStateStopped;
    case "terminated": return labels.rdStateTerminated;
    case "stopping": return labels.rdStateStopping;
    case "closed": return labels.rdStateClosed;
    case "cleanup_failed": return labels.rdStateCleanupFailed;
    case "lost": return labels.rdStateLost;
    default: return state;
  }
}

export function reasonWord(reason: string, labels: AppCopy): string {
  switch (reason) {
    case "breakpoint":
    case "function breakpoint":
      return labels.rdReasonBreakpoint;
    case "step": return labels.rdReasonStep;
    case "exception": return labels.rdReasonException;
    case "pause": return labels.rdReasonPause;
    case "entry": return labels.rdReasonEntry;
    default: return reason;
  }
}

export function ownerWord(owner: string, labels: AppCopy): string {
  return owner === "agent" ? labels.rdOwnerAgent : labels.rdOwnerHuman;
}

/** "Until 14:32": Core ends the session at its deadline. A 24-hour clock in either language. */
export function deadlineText(session: Pick<ProgramDebugSession, "deadline">, labels: AppCopy): string {
  const at = new Date(session.deadline);
  if (Number.isNaN(at.getTime()) || at.getUTCFullYear() < 2000) return "";
  const pad = (value: number) => String(value).padStart(2, "0");
  return fill(labels.rdDeadline, { time: `${pad(at.getHours())}:${pad(at.getMinutes())}` });
}

/**
 * What Core did when the session was stopped (DESIGN §3.7). Core reports "disconnect" whenever the
 * adapter answered the disconnect request, with or without terminateDebuggee
 * (internal/debugger/control.go Disconnect), so what was asked tells the two apart. A detach says only
 * that the debugger let go: whether the program still runs is not known here (Core reports no pid for a
 * launched program), and one lldb started can end with it (M4-L13, `DEBUG-DETACH-001`).
 */
export function cleanupText(cleanup: string, terminate: boolean, adapterId: string, labels: AppCopy): string {
  const detached = adapterId === "lldb" ? labels.rdCleanupDetachedLldb : labels.rdCleanupDetached;
  switch (cleanup) {
    case "disconnect": return terminate ? labels.rdCleanupTerminated : detached;
    case "detach": return detached;
    case "kill": return labels.rdCleanupKilled;
    default: return cleanup;
  }
}

export function errorMessage(cause: unknown): string {
  return cause instanceof Error ? cause.message : String(cause);
}

/** Core's debugger refusals, in plain language; anything else is shown as Core wrote it. */
export function coreErrorText(cause: unknown, labels: AppCopy): string {
  const text = errorMessage(cause);
  if (text.includes("debug target must be a workspace file")) return labels.rdErrorTarget;
  if (text.includes("program debugging is disabled or not authorized")) return labels.rdErrorNotAuthorized;
  if (text.includes("debug control epoch is stale") || text.startsWith("STALE_EPOCH:")) return labels.rdErrorStale;
  if (text.includes("debug operation unavailable in current state")) return labels.rdErrorState;
  if (text.includes("debug session not found")) return labels.rdErrorNotFound;
  if (text.includes("debug operation denied")) return labels.rdErrorDenied;
  return text;
}
