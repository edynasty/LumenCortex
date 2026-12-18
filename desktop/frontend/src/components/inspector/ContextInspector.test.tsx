import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ContextGraphView } from "../../lib/context-evidence-types";
import { copy } from "../../lib/i18n/app-copy";
import type { RuntimeEvent } from "../../types";

const bridge = vi.hoisted(() => ({ contextGraph: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge }));

import { ContextInspector } from "./ContextInspector";
import { focusContextNode, resetContextGraphStore } from "../../lib/context-graph-store";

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
  // A block body: a function returned from beforeEach would run as a teardown, calling the mock.
  beforeEach(() => { bridge.contextGraph.mockReset(); resetContextGraphStore(); });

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

  // Core can name one node for several reasons: the list shows the node once, for its most pressing one.
  it("shows a node Core names twice once, for its most pressing reason", async () => {
    const check = { nodeId: "experience:x", reason: "experience_condition_check", summary: "Implicit rowid breaks", sourceRef: "cognition:x@3", validation: "contested", freshness: "requires_condition_check" };
    bridge.contextGraph.mockResolvedValue(graph(1, { attention: [check, { ...check, reason: "experience_counterexample" }] }));
    render(<ContextInspector sessionId="s1" events={[]} labels={labels} />);
    const item = (await screen.findByText(labels.ctxExperienceCounterexample)).closest("li");
    expect(item).toHaveClass("tone-bad");
    expect(screen.queryByText(labels.ctxExperienceConditionCheck)).toBeNull();
    expect(document.querySelectorAll(".ctx-attention-item")).toHaveLength(1);
    const section = screen.getByText(labels.contextAttention).closest("section");
    expect(section?.querySelector(".tp-pane-count")).toHaveTextContent("1");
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
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent(labels.regionUnsupported));
    expect(screen.queryByText(/is not a function/)).toBeNull();
  });

  // DTI-R-01: the new-task page has no session; Core refuses a graph read for "", so none is made.
  it("reads nothing and shows nothing without a session", async () => {
    bridge.contextGraph.mockImplementation(() => { throw new Error("no read without a session"); });
    const { container } = render(<ContextInspector sessionId="" events={[]} labels={labels} />);
    await act(async () => undefined);
    expect(bridge.contextGraph).not.toHaveBeenCalled();
    expect(container).toBeEmptyDOMElement();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("shows a failed read as the area's banner, never Core's raw text, and retries", async () => {
    bridge.contextGraph.mockRejectedValueOnce(new Error("open /Users/demo/.lumencortex/db: disk I/O error"));
    render(<ContextInspector sessionId="s1" events={[]} labels={labels} />);
    expect(await screen.findByRole("alert")).toHaveTextContent(labels.regionLoadFailed);
    expect(screen.queryByText(/disk I\/O/)).toBeNull();
    bridge.contextGraph.mockResolvedValue(graph(1));
    fireEvent.click(screen.getByRole("button", { name: labels.regionRetry }));
    expect(await screen.findByText(/Version 1/)).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("says the graph is bounded when Core pruned it", async () => {
    bridge.contextGraph.mockResolvedValue(graph(1, { prunedThrough: 40 }));
    render(<ContextInspector sessionId="s1" events={[]} labels={labels} />);
    expect(await screen.findByText(new RegExp(labels.ctxTruncated.slice(0, 20)))).toBeInTheDocument();
  });

  // CP-F08 §6.4: only a path reference inside the checkout is a file; a memory, a record or a path
  // outside the checkout is shown as what it is and never offered as a file to open.
  it("offers to open a checkout file source and nothing else", async () => {
    const onOpenSource = vi.fn();
    bridge.contextGraph.mockResolvedValue(graph(1, {
      nodes: [
        ...graph(1).nodes,
        { id: "reference:out", kind: "reference", summary: "path: ../secret.txt", sourceRef: "../secret.txt", status: "included", validation: "record_checked", freshness: "unknown" },
        { id: "verification", kind: "verification", summary: "Verification: failed", sourceRef: "task_state:4:verification", status: "failed", validation: "record_checked", freshness: "stale" },
      ],
    }));
    render(<ContextInspector sessionId="s1" events={[]} labels={labels} onOpenSource={onOpenSource} />);
    const open = await screen.findAllByRole("button", { name: labels.ctxOpenSource });
    expect(open).toHaveLength(1);
    fireEvent.click(open[0]);
    expect(onOpenSource).toHaveBeenCalledWith("a.go");
    const outside = screen.getByTitle("../secret.txt").closest(".ctx-source");
    expect(outside).toHaveTextContent(labels.ctxSourceUnknown);
    expect(screen.getByTitle("task_state:4:verification").closest(".ctx-source")).toHaveTextContent(labels.ctxSourceRecord);
    expect(screen.getAllByTitle("cognition:x@3")[0].closest(".ctx-source")).toHaveTextContent(labels.ctxSourceMemory);
  });

  it("brings the item a whisper names into view on its session's page only", async () => {
    bridge.contextGraph.mockResolvedValue(graph(1));
    render(<ContextInspector sessionId="s1" events={[]} labels={labels} />);
    const item = (await screen.findByText(labels.ctxExperienceCounterexample)).closest("li");
    act(() => focusContextNode("s2", "experience:x"));
    expect(item).not.toHaveClass("is-flash");
    act(() => focusContextNode("s1", "experience:x"));
    expect(item).toHaveClass("is-flash");
  });

  it("shares one read with another reader of the same session", async () => {
    bridge.contextGraph.mockResolvedValue(graph(1));
    render(<><ContextInspector sessionId="s1" events={[]} labels={labels} /><ContextInspector sessionId="s1" events={[]} labels={labels} /></>);
    await screen.findAllByText(/Version 1/);
    expect(bridge.contextGraph).toHaveBeenCalledTimes(1);
  });
});
