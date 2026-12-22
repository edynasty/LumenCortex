import { describe, expect, it } from "vitest";
import { attentionTone, PHASE_GLYPH, phaseFolder, reviewReady, sessionPhase, type PhaseFolder, type SessionPhase } from "./session-phase";

// module-2-agents DESIGN §2: every stored status, run here or not, and where it is filed.
const TABLE: [status: string | undefined, activeHere: boolean, phase: SessionPhase, folder: PhaseFolder][] = [
  ["running", true, "running", "running"],
  ["running", false, "elsewhere", "running"],
  ["waiting_gate", false, "gate", "attention"],
  ["failed", false, "failed", "attention"],
  ["interrupted", false, "interrupted", "attention"],
  ["created", false, "created", "created"],
  ["completed", false, "completed", "completed"],
  // HB-UNK-01: a status this build does not know is filed as unknown, never as ended.
  ["something-new", false, "unknown", "unknown"],
  [undefined, false, "unknown", "unknown"],
  ["", false, "unknown", "unknown"],
  // A run in this process outranks whatever the store still says.
  ["created", true, "running", "running"],
  ["interrupted", true, "running", "running"],
  ["waiting_gate", true, "running", "running"],
];

describe("sessionPhase", () => {
  it.each(TABLE)("files %s (run here: %s) as %s in %s", (status, activeHere, phase, folder) => {
    expect(sessionPhase(status, activeHere)).toBe(phase);
    expect(phaseFolder(sessionPhase(status, activeHere))).toBe(folder);
  });

  it("gives a tone only to the phases that need you", () => {
    expect(attentionTone("gate")).toBe("warning");
    expect(attentionTone("failed")).toBe("danger");
    expect(attentionTone("interrupted")).toBe("danger");
    for (const phase of ["running", "elsewhere", "created", "completed", "unknown"] as const) expect(attentionTone(phase)).toBeUndefined();
  });

  it("draws an unknown status with its own glyph, not the idle or ended one", () => {
    expect(PHASE_GLYPH.unknown.icon).toBe("unknown");
    expect(PHASE_GLYPH.unknown.icon).not.toBe(PHASE_GLYPH.created.icon);
    expect(PHASE_GLYPH.unknown.icon).not.toBe(PHASE_GLYPH.completed.icon);
  });
});

describe("reviewReady", () => {
  it("passes Core's value on for the known statuses that have run", () => {
    expect(reviewReady(true, "completed")).toBe(true);
    expect(reviewReady(true, "interrupted")).toBe(true);
    expect(reviewReady(false, "completed")).toBe(false);
  });

  it("never says ready for a session not started or in a status this build does not know", () => {
    expect(reviewReady(true, "created")).toBe(false);
    expect(reviewReady(true, "paused_v2")).toBe(false);
    expect(reviewReady(true, undefined)).toBe(false);
  });
});
