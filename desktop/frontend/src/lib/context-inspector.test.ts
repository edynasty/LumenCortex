import { describe, expect, it } from "vitest";
import { contextTone, contextWord, graphBehind, graphReadError, groupNodes } from "./context-inspector";
import type { ContextGraphView, ContextNode } from "./context-evidence-types";
import { copy } from "./i18n/app-copy";

const node = (id: string, kind: string): ContextNode => ({ id, kind, sourceRef: id, status: "", validation: "", freshness: "" });

describe("groupNodes", () => {
  it("files each kind Core reports and keeps a kind it does not know under Other", () => {
    const groups = groupNodes([node("s", "session"), node("x", "experience"), node("r", "reference"), node("n", "note"), node("t", "tool"), node("v", "verification"), node("f", "future_kind")]);
    expect(groups.experience.map((n) => n.id)).toEqual(["x"]);
    expect(groups.sources.map((n) => n.id)).toEqual(["r", "n"]);
    expect(groups.execution.map((n) => n.id)).toEqual(["t", "v"]);
    expect(groups.other.map((n) => n.id)).toEqual(["f"]);
  });
});

describe("contextWord", () => {
  it("translates Core's words in both languages and leaves an unknown word to be shown raw", () => {
    for (const labels of [copy.en, copy["zh-CN"]]) {
      for (const word of ["record_checked", "unverified", "contested", "current", "stale", "historical", "requires_condition_check", "experience_counterexample", "unresolved_verification"]) {
        expect(contextWord(word, labels)).toBeTruthy();
      }
      expect(contextWord("verified_by_oracle", labels)).toBeUndefined();
    }
  });
});

describe("contextTone", () => {
  it("marks a counterexample bad and a stale check a warning", () => {
    expect(contextTone("experience_counterexample", "requires_condition_check")).toBe("bad");
    expect(contextTone("", "stale")).toBe("warn");
    expect(contextTone("selected_reference", "current")).toBe("neutral");
  });
});

describe("graphBehind", () => {
  const graph = { capturedAt: "2026-09-22T01:20:00Z" } as ContextGraphView;
  const event = (at: string, sessionId = "s1") => ({ seq: 1, at, type: "tool.end", sessionId });
  it("says behind only for a newer event of the same session", () => {
    expect(graphBehind(graph, [event("2026-09-22T01:19:59Z")], "s1")).toBe(false);
    expect(graphBehind(graph, [event("2026-09-22T01:20:01Z", "other")], "s1")).toBe(false);
    expect(graphBehind(graph, [event("2026-09-22T01:20:01Z")], "s1")).toBe(true);
    expect(graphBehind(undefined, [event("2026-09-22T01:20:01Z")], "s1")).toBe(false);
    expect(graphBehind({ capturedAt: "" } as ContextGraphView, [event("2026-09-22T01:20:01Z")], "s1")).toBe(false);
  });
});

describe("graphReadError", () => {
  it("tells a projection race and a missing binding from other failures", () => {
    expect(graphReadError(new Error("context changed during projection; refresh"))).toBe("changed");
    expect(graphReadError(new TypeError("api(...).GetContextGraph is not a function"))).toBe("unsupported");
    expect(graphReadError(new Error("permission denied"))).toBe("other");
  });
});
