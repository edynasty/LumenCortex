import type { IconName } from "../components/primitives/icons";
import type { TaskStateInfo } from "../types";

/**
 * The one status vocabulary of the Agents workspace (module-2-agents DESIGN §2). The sidebar groups,
 * the Focus Pulse, All Sessions and the home page all classify a session through `sessionPhase`, so no
 * two surfaces disagree about whether a session needs you.
 */
export type SessionPhase = "running" | "elsewhere" | "gate" | "failed" | "interrupted" | "created" | "completed" | "unknown";

/**
 * Where a phase files a session: the All Sessions folders and board columns, and the sidebar's first
 * groups. A status this build does not know has a folder of its own (HB-UNK-01, Core HP-08): it is not
 * said to be ended, running or waiting for you, because none of that is known.
 */
export type PhaseFolder = "attention" | "running" | "created" | "completed" | "unknown";

/**
 * A session's phase from its durable status and whether this process runs it. A run in this process
 * outranks the stored status (it is about to be written); a durably running session this process does
 * not run belongs to another process or engine.
 */
export function sessionPhase(status: string | undefined, activeHere: boolean): SessionPhase {
  if (activeHere) return "running";
  switch (status) {
    case "running": return "elsewhere";
    case "waiting_gate": return "gate";
    case "failed": return "failed";
    case "interrupted": return "interrupted";
    case "created": return "created";
    case "completed": return "completed";
    default: return "unknown";
  }
}

/**
 * Core's review flag describes the objective, not the run. An open objective with no obligations can
 * have that flag before, during or after an unsuccessful run. Only a completed turn is up for review.
 */
export function reviewReady(info: Pick<TaskStateInfo, "state" | "readyForReview"> | null, status: string | undefined, activeHere: boolean): boolean {
  return info?.readyForReview === true && info.state.resolution?.state === "open" && sessionPhase(status, activeHere) === "completed";
}

/**
 * Interrupted needs you as much as failed does: the goal is not done and nothing will continue it on
 * its own, whoever stopped it.
 */
export function phaseFolder(phase: SessionPhase): PhaseFolder {
  switch (phase) {
    case "gate":
    case "failed":
    case "interrupted":
      return "attention";
    case "running":
    case "elsewhere":
      return "running";
    case "created":
      return "created";
    case "completed":
      return "completed";
    case "unknown":
      return "unknown";
  }
}

/** The tone of a phase that needs you; none for the others. */
export function attentionTone(phase: SessionPhase): "warning" | "danger" | undefined {
  if (phase === "gate") return "warning";
  if (phase === "failed" || phase === "interrupted") return "danger";
  return undefined;
}

/**
 * The glyph of a phase that is not this process's live run (that one draws the running indicator).
 * The tone class only colours it; the label beside it always says the same thing in words.
 */
export const PHASE_GLYPH: Record<SessionPhase, { icon: IconName; tone: string }> = {
  running: { icon: "subagent", tone: "is-elsewhere" },
  elsewhere: { icon: "subagent", tone: "is-elsewhere" },
  gate: { icon: "gate", tone: "is-gate" },
  failed: { icon: "failed", tone: "is-failed" },
  interrupted: { icon: "interrupted", tone: "is-interrupted" },
  created: { icon: "idle", tone: "is-idle" },
  completed: { icon: "done", tone: "is-ended" },
  unknown: { icon: "unknown", tone: "is-unknown" },
};

/**
 * The colour class of a phase's status word, the same on every surface that writes it (DESIGN §2).
 * The neutral phases are quiet; each surface's stylesheet says what quiet looks like there.
 */
export const PHASE_HINT: Record<SessionPhase, string> = {
  running: "hint-running",
  elsewhere: "is-quiet",
  gate: "hint-gate",
  failed: "hint-failed",
  interrupted: "hint-failed",
  created: "is-quiet",
  completed: "is-quiet",
  unknown: "is-quiet",
};

/** The glyph for a stored status alone, where this process's runs are not in view. */
export function statusGlyph(status: string | undefined): { icon: IconName; tone: string } {
  return PHASE_GLYPH[sessionPhase(status, false)];
}
