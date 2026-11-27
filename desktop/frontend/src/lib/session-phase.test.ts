import { describe, expect, it } from "vitest";
import { attentionTone, phaseFolder, sessionPhase, type PhaseFolder, type SessionPhase } from "./session-phase";

// module-2-agents DESIGN §2: every stored status, run here or not, and where it is filed.
const TABLE: [status: string | undefined, activeHere: boolean, phase: SessionPhase, folder: PhaseFolder][] = [
  ["running", true, "running", "running"],
  ["running", false, "elsewhere", "running"],
  ["waiting_gate", false, "gate", "attention"],
  ["failed", false, "failed", "attention"],
  ["interrupted", false, "interrupted", "attention"],
  ["created", false, "created", "created"],
  ["completed", false, "completed", "completed"],
  ["something-new", false, "unknown", "completed"],
  [undefined, false, "unknown", "completed"],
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
});
