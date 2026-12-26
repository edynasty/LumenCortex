import { describe, expect, it } from "vitest";
import { copy } from "../lib/i18n/app-copy";
import type { AgentEntry } from "../types";
import {
  DELEGATION_ORDER, POLICY_ORDER, dedupeAgentName, underCeiling, validateAgentDraft,
} from "./agent-catalog";

const labels = copy.en;

function draft(overrides: Partial<AgentEntry> = {}): AgentEntry {
  return {
    id: "hybrid", name: "Hybrid", description: "", use: "conversation", policy: "full", delegation: "isolated",
    instructions: "", models: null, builtin: false, source: "global", digest: "", forConversation: true, editable: true,
    ...overrides,
  };
}

// The composer must show what Core runs: min(grant, ceiling) (ADR-0009), never the uncapped grant.
describe("underCeiling", () => {
  it.each([
    ["full", "read-only", ["read-only"], "read-only"],
    ["read-only", "read-only", ["read-only"], "read-only"],
    ["full", "workspace", ["read-only", "workspace"], "workspace"],
    ["read-only", "workspace", ["read-only", "workspace"], "read-only"],
    ["workspace", "full", ["read-only", "workspace", "full"], "workspace"],
  ] as const)("policy grant %s under ceiling %s", (grant, ceiling, allowed, effective) => {
    expect(underCeiling(POLICY_ORDER, grant, ceiling)).toEqual({ allowed, effective });
  });

  it("caps delegation the same way", () => {
    expect(underCeiling(DELEGATION_ORDER, "isolated", "propose")).toEqual({ allowed: ["none", "propose"], effective: "propose" });
    expect(underCeiling(DELEGATION_ORDER, "isolated", "none")).toEqual({ allowed: ["none"], effective: "none" });
  });
});

describe("agent catalog bounds", () => {
  it("checks UTF-8 bytes at the description and instruction limits", () => {
    const description = "测".repeat(1365) + "a";
    const instructions = "测".repeat(43690) + "ab";
    expect(validateAgentDraft(draft({ description, instructions }), [], labels)).toBe("");
    expect(validateAgentDraft(draft({ description: description + "x" }), [], labels)).toBe(labels.agentDescriptionTooLong);
    expect(validateAgentDraft(draft({ instructions: instructions + "x" }), [], labels)).toBe(labels.agentInstructionsTooLong);
  });

  it("counts disabled custom definitions and allocates unique names past 99", () => {
    const agents = Array.from({ length: 128 }, (_, i) => draft({
      id: `copy-${i}`, name: i === 0 ? "Planner" : `Planner ${i + 1}`, disabled: i === 0,
    }));
    expect(dedupeAgentName("Planner", agents)).toBe("Planner 129");
    const added = draft({ id: "", name: "New role" });
    expect(validateAgentDraft(added, agents, labels)).toBe(labels.agentLimitReached);
    expect(validateAgentDraft(added, agents.slice(1), labels)).toBe("");
  });
});

// Core treats every non-conversation use as delegation: the ceiling is read-only or workspace, a
// description is required, and delegation is cleared (the backend sends none).
describe("validateAgentDraft for a delegated agent", () => {
  it("requires a read-only or workspace ceiling", () => {
    expect(validateAgentDraft(draft({ use: "both", description: "Runs both." }), [], labels)).toBe(labels.agentDelegationPolicy);
    expect(validateAgentDraft(draft({ use: "delegation", description: "Reads." }), [], labels)).toBe(labels.agentDelegationPolicy);
  });

  it("requires a description", () => {
    expect(validateAgentDraft(draft({ use: "both", policy: "read-only" }), [], labels)).toBe(labels.agentDelegationNeedsDescription);
    expect(validateAgentDraft(draft({ use: "delegation", policy: "workspace", description: " " }), [], labels))
      .toBe(labels.agentDelegationNeedsDescription);
  });

  it("accepts a both agent that Core can load, and a conversation agent with no ceiling", () => {
    expect(validateAgentDraft(draft({ use: "both", policy: "read-only", description: "Runs both." }), [], labels)).toBe("");
    expect(validateAgentDraft(draft(), [], labels)).toBe("");
  });
});
