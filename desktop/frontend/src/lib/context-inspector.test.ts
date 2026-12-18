import { describe, expect, it } from "vitest";
import { contextTone, contextWhisper, contextWord, dedupeAttention, graphBehind, graphRaced, groupNodes, sourceKind } from "./context-inspector";
import type { AttentionItem } from "./context-evidence-types";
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

describe("graphRaced", () => {
  it("tells a projection race from every other failure", () => {
    expect(graphRaced(new Error("context changed during projection; refresh"))).toBe(true);
    expect(graphRaced(new TypeError("api(...).GetContextGraph is not a function"))).toBe(false);
    expect(graphRaced(new Error("permission denied"))).toBe(false);
  });
});

const attention = (nodeId: string, reason: string, freshness = "current"): AttentionItem => ({ nodeId, reason, summary: nodeId, sourceRef: nodeId, validation: "record_checked", freshness });
const withAttention = (items: AttentionItem[]): ContextGraphView => ({ sessionId: "s1", stateVersion: 1, capturedAt: "", nodes: [], links: [], attention: items, truncated: false, prunedThrough: 0, rejectedCandidates: 0 });

describe("contextWhisper", () => {
  it("whispers a counterexample before stale evidence before a condition check, counting its own kind", () => {
    const whisper = contextWhisper(withAttention([
      attention("experience:a", "experience_condition_check", "requires_condition_check"),
      attention("verification", "unresolved_verification", "stale"),
      attention("experience:b", "experience_counterexample", "requires_condition_check"),
      attention("experience:c", "experience_counterexample", "requires_condition_check"),
    ]));
    expect(whisper).toEqual({ kind: "counterexample", count: 2, nodeId: "experience:b", total: 4 });
    expect(contextWhisper(withAttention([attention("verification", "unresolved_verification", "stale")]))?.kind).toBe("stale");
    expect(contextWhisper(withAttention([attention("experience:a", "experience_condition_check", "requires_condition_check")]))?.kind).toBe("condition");
  });

  // Core can name one node for several reasons (CP-F08): the whisper counts nodes, not entries.
  it("counts a node Core names twice once", () => {
    expect(contextWhisper(withAttention([
      attention("experience:a", "experience_counterexample", "requires_condition_check"),
      attention("experience:a", "experience_condition_check", "requires_condition_check"),
      attention("experience:a", "experience_counterexample", "requires_condition_check"),
    ]))).toEqual({ kind: "counterexample", count: 1, nodeId: "experience:a", total: 1 });
  });

  it("stays quiet for attention that has its own surface, and without a snapshot", () => {
    expect(contextWhisper(withAttention([
      attention("reference:r", "selected_reference"),
      attention("tool:x", "recent_tool_failure", "historical"),
      attention("verification", "unresolved_verification", "current"),
      attention("worker:w", "worker_result"),
    ]))).toBeUndefined();
    expect(contextWhisper(undefined)).toBeUndefined();
  });
});

describe("dedupeAttention", () => {
  it("keeps one entry per node, the most pressing, in the order the nodes first appear", () => {
    const counterexample = attention("experience:a", "experience_counterexample", "requires_condition_check");
    const failure = attention("tool:x", "recent_tool_failure", "historical");
    const reference = attention("reference:r", "selected_reference");
    expect(dedupeAttention([
      attention("experience:a", "experience_condition_check", "requires_condition_check"),
      reference,
      attention("tool:x", "selected_reference", "stale"),
      counterexample,
      failure,
      attention("reference:r", "worker_result"),
    ])).toEqual([counterexample, reference, failure]);
  });

  it("prefers a counterexample to any other bad reason, and the first of equals", () => {
    const first = attention("verification", "unresolved_verification", "stale");
    const counterexample = { ...attention("verification", "experience_counterexample"), summary: "second" };
    expect(dedupeAttention([first, attention("verification", "unresolved_delivery"), counterexample])).toEqual([counterexample]);
    expect(dedupeAttention([first, attention("verification", "unresolved_delivery")])).toEqual([first]);
    expect(dedupeAttention([])).toEqual([]);
  });
});

describe("sourceKind", () => {
  const ref = (kind: string, sourceRef: string, summary?: string) => sourceKind({ kind, sourceRef, summary });
  it("treats only a path reference inside the checkout as a file", () => {
    expect(ref("reference", "src/a.go", "path: src/a.go")).toBe("file");
    expect(ref("reference", "../a.go", "path: ../a.go")).toBe("unknown");
    expect(ref("reference", "/etc/passwd", "path: /etc/passwd")).toBe("unknown");
    expect(ref("reference", "C:/x", "path: C:/x")).toBe("unknown");
    expect(ref("reference", "src/a.go", "thread: src/a.go")).toBe("session");
    // A summary Core did not write as "path: <ref>" proves nothing.
    expect(ref("reference", "src/a.go", "src/a.go")).toBe("unknown");
  });

  it("names records, memory and sessions by Core's ref forms and leaves anything else unknown", () => {
    expect(ref("verification", "task_state:3:verification")).toBe("record");
    expect(ref("tool", "event:e1")).toBe("record");
    expect(ref("tool", "message:s1:4")).toBe("record");
    expect(ref("note", "note:n1")).toBe("record");
    expect(ref("experience", "cognition:x@2")).toBe("memory");
    expect(ref("worker", "session:w1")).toBe("session");
    expect(ref("tool", "src/a.go")).toBe("unknown");
  });
});
