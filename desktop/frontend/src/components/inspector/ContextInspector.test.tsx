import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ContextGraphView } from "../../lib/context-evidence-types";
import { copy } from "../../lib/i18n/app-copy";
import type { RuntimeEvent } from "../../types";

const bridge = vi.hoisted(() => ({ contextGraph: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge }));

import { ContextInspector } from "./ContextInspector";

const labels = copy.en;
const graph = (version: number, extra: Partial<ContextGraphView> = {}): ContextGraphView => ({
  sessionId: "s1",
  stateVersion: version,
  capturedAt: "2026-09-22T01:20:00Z",
  nodes: [
    { id: "s1", kind: "session", sourceRef: "s1", status: "context", validation: "record_checked", freshness: "current" },
    { id: "experience:x", kind: "experience", summary: "Implicit rowid breaks", sourceRef: "cognition:x@3", status: "needs_revision", validation: "contested", freshness: "requires_condition_check" },
    { id: "reference:r", kind: "reference", summary: "path: a.go", sourceRef: "a.go", status: "included", validation: "record_checked", freshness: "oracle_fresh" },
  ],
  links: [],
  attention: [{ nodeId: "experience:x", reason: "experience_counterexample", summary: "Implicit rowid breaks", sourceRef: "cognition:x@3", validation: "contested", freshness: "requires_condition_check" }],
  truncated: false,
  prunedThrough: 0,
  rejectedCandidates: 0,
  ...extra,
});

describe("ContextInspector", () => {
  beforeEach(() => bridge.contextGraph.mockReset());

  it("puts a counterexample first, in words, and shows a word it does not know as Core wrote it", async () => {
    bridge.contextGraph.mockResolvedValue(graph(1));
    render(<ContextInspector sessionId="s1" events={[]} labels={labels} />);
    const attention = await screen.findByText(labels.ctxExperienceCounterexample);
    expect(attention.closest("li")).toHaveClass("tone-bad");
    expect(screen.getByText(labels.ctxGroupExperience)).toBeInTheDocument();
    expect(screen.getByText("oracle_fresh").tagName).toBe("CODE");
    // The session root is the graph's anchor, not a source.
    expect(screen.queryByText(labels.ctxGroupOther)).toBeNull();
  });

  it("keeps the last snapshot on screen while it refreshes", async () => {
    bridge.contextGraph.mockResolvedValueOnce(graph(1));
    render(<ContextInspector sessionId="s1" events={[]} labels={labels} />);
    await screen.findByText(/Version 1/);
    let resolve: (value: ContextGraphView) => void = () => {};
    bridge.contextGraph.mockReturnValueOnce(new Promise((done) => { resolve = done; }));
    fireEvent.click(screen.getByRole("button", { name: labels.runtimeRefresh }));
    expect(screen.getByText(/Version 1/)).toBeInTheDocument();
    expect(screen.getByText(labels.ctxRefreshing)).toBeInTheDocument();
    await act(async () => resolve(graph(2)));
    expect(screen.getByText(/Version 2/)).toBeInTheDocument();
  });

  it("says when the run has moved past the snapshot", async () => {
    bridge.contextGraph.mockResolvedValue(graph(1));
    const { rerender } = render(<ContextInspector sessionId="s1" events={[]} labels={labels} />);
    await screen.findByText(/Version 1/);
    expect(screen.queryByText(labels.ctxBehind)).toBeNull();
    const later: RuntimeEvent[] = [{ seq: 9, at: "2026-09-22T01:21:00Z", type: "tool.end", sessionId: "s1" }];
    rerender(<ContextInspector sessionId="s1" events={later} labels={labels} />);
    expect(screen.getByText(labels.ctxBehind)).toBeInTheDocument();
  });

  it("explains a projection race and a Core without the graph instead of the raw error", async () => {
    bridge.contextGraph.mockRejectedValueOnce(new Error("context changed during projection; refresh"));
    const { unmount } = render(<ContextInspector sessionId="s1" events={[]} labels={labels} />);
    expect(await screen.findByRole("alert")).toHaveTextContent(labels.ctxChanged);
    unmount();
    bridge.contextGraph.mockRejectedValueOnce(new TypeError("api(...).GetContextGraph is not a function"));
    render(<ContextInspector sessionId="s1" events={[]} labels={labels} />);
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent(labels.ctxUnsupported));
  });

  it("says the graph is bounded when Core pruned it", async () => {
    bridge.contextGraph.mockResolvedValue(graph(1, { prunedThrough: 40 }));
    render(<ContextInspector sessionId="s1" events={[]} labels={labels} />);
    expect(await screen.findByText(new RegExp(labels.ctxTruncated.slice(0, 20)))).toBeInTheDocument();
  });
});
