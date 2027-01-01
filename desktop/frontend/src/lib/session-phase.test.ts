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
  const ready = { state: { resolution: { state: "open" } }, readyForReview: true };

  it.each(TABLE)("requires a completed run (status: %s, run here: %s)", (status, activeHere, phase) => {
    expect(reviewReady(ready, status, activeHere)).toBe(phase === "completed");
  });

  it("does not carry review readiness into a new local run or infer it without Core's approval", () => {
    expect(reviewReady(ready, "completed", true)).toBe(false);
    expect(reviewReady({ ...ready, readyForReview: false }, "completed", false)).toBe(false);
    expect(reviewReady(null, "completed", false)).toBe(false);
  });

  it.each(["done", "dropped", "future_state"])("never treats a %s objective as open", (state) => {
    expect(reviewReady({ ...ready, state: { resolution: { state } } }, "completed", false)).toBe(false);
  });
});
