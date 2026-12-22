import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { SubagentNode } from "../../types";
import { SubagentTreePanel } from "./SubagentTreePanel";

const en = copy.en;
const labels = { ...en, title: "Subagents", empty: "No subagents", imported: en.subagentImported, incomplete: en.subagentTreeIncomplete, withdrawn: en.subagentWithdrawn };

function node(overrides: Partial<SubagentNode> = {}): SubagentNode {
  return {
    sessionId: "child-1",
    parentSessionId: "parent-1",
    kind: "subagent",
    mode: "imported",
    goal: "Scout1 (scout)",
    status: "completed",
    active: false,
    createdAt: "2026-10-22T00:00:00Z",
    updatedAt: "2026-10-22T00:00:00Z",
    runtime: { kind: "local", path: "/tmp/workspace" },
    ...overrides,
  };
}

const lineOf = (goal: string) => screen.getByRole("button", { name: new RegExp(goal) }).querySelector("small");

describe("SubagentTreePanel", () => {
  it("labels an imported OMP child separately from its execution status", () => {
    render(<SubagentTreePanel nodes={[node()]} labels={labels} onOpenSession={vi.fn()} />);
    expect(lineOf("Scout1")).toHaveTextContent(`${en.subagentImported} · ${en.completed}`);
  });

  it("does not label a native child as imported", () => {
    render(<SubagentTreePanel nodes={[node({ mode: "read-only" })]} labels={labels} onOpenSession={vi.fn()} />);
    expect(lineOf("Scout1")).toHaveTextContent(en.completed);
    expect(lineOf("Scout1")).not.toHaveTextContent(en.subagentImported);
  });

  // module-2-agents DESIGN §2: the tree says a child's status in the sidebar's words, glyph and tone,
  // and never shows Core's raw status string for a status this build knows.
  it("writes every known status in the shared vocabulary, with its tone", () => {
    const children = [
      node({ sessionId: "g", goal: "Gate child", mode: "read-only", status: "waiting_gate" }),
      node({ sessionId: "f", goal: "Failed child", mode: "read-only", status: "failed" }),
      node({ sessionId: "e", goal: "Elsewhere child", mode: "read-only", status: "running" }),
      node({ sessionId: "c", goal: "Created child", mode: "read-only", status: "created" }),
      node({ sessionId: "r", goal: "Live child", mode: "read-only", status: "waiting_gate", active: true }),
    ];
    render(<SubagentTreePanel nodes={children} labels={labels} onOpenSession={vi.fn()} />);
    // No line shows Core's raw status string for a status this build knows.
    for (const raw of ["waiting_gate", "failed", "running", "created"]) {
      expect(screen.queryByText(raw, { exact: true })).not.toBeInTheDocument();
    }
    const expectations: [string, string, string][] = [
      ["Gate child", en.waiting, "hint-gate"],
      ["Failed child", en.failed, "hint-failed"],
      ["Elsewhere child", en.runningElsewhere, "is-quiet"],
      ["Created child", en.created, "is-quiet"],
      // This process's run outranks the stored status.
      ["Live child", en.active, "hint-running"],
    ];
    for (const [goal, word, tone] of expectations) {
      expect(lineOf(goal)).toHaveTextContent(word);
      expect(lineOf(goal)?.querySelector(".subagent-status")).toHaveClass(tone);
    }
    // Only the live run draws the activity ring; the others draw their phase's glyph.
    const marks = screen.getAllByRole("button").map((button) => button.querySelector(".subagent-state > *"));
    expect(marks.filter((mark) => mark?.classList.contains("lumen-indicator"))).toHaveLength(1);
    expect(screen.getByRole("button", { name: /Gate child/ }).querySelector(".status-glyph")).toHaveClass("is-gate");
  });

  it("shows a status this build does not know as Core stored it", () => {
    render(<SubagentTreePanel nodes={[node({ mode: "read-only", status: "paused" })]} labels={labels} onOpenSession={vi.fn()} />);
    expect(lineOf("Scout1")).toHaveTextContent("paused");
  });

  it("does not show a complete empty tree or offer to open a withdrawn child", () => {
    const onOpenSession = vi.fn();
    const { rerender } = render(<SubagentTreePanel nodes={[]} incomplete labels={labels} onOpenSession={onOpenSession} />);
    expect(screen.getByRole("status")).toHaveTextContent(labels.incomplete);
    expect(screen.queryByText(labels.empty)).not.toBeInTheDocument();
    rerender(<SubagentTreePanel nodes={[node({ withdrawn: true, runtime: undefined, goal: "", status: "" })]} incomplete labels={labels} onOpenSession={onOpenSession} />);
    expect(screen.getByRole("button", { name: new RegExp(labels.withdrawn) })).toBeDisabled();
  });

  it("offers recovery for a native child but not for imported history", () => {
    const native = node({ sessionId: "native", mode: "read-only", status: "interrupted" });
    render(<SubagentTreePanel nodes={[node(), native]} labels={labels} onOpenSession={vi.fn()} parentId="parent-1" workspaceGeneration={7} />);
    expect(screen.getAllByText(labels.childRecovery.title)).toHaveLength(1);
    expect(screen.getByText(labels.childRecovery.title).closest(".subagent-tree-node")).toHaveTextContent(labels.interrupted);
  });

  it("opens the selected child session", () => {
    const onOpenSession = vi.fn();
    render(<SubagentTreePanel nodes={[node()]} labels={labels} onOpenSession={onOpenSession} />);
    fireEvent.click(screen.getByRole("button", { name: /Scout1/ }));
    expect(onOpenSession).toHaveBeenCalledWith("child-1");
  });
});
