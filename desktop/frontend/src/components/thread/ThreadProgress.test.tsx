import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import type { SubagentNode } from "../../types";
import { ThreadProgress } from "./ThreadProgress";

const labels = { plan: "Plan", running: "Running", waiting: "Waiting", subagents: "subagents", subagentsOpen: "Running subagents", subagentUnnamed: "Unnamed subagent" };
const node = (sessionId: string, goal: string, agent?: string): SubagentNode => ({
  sessionId, goal, agent, kind: "subagent", status: "running", active: true, createdAt: "", updatedAt: "", runtime: { kind: "local", path: "/repo" },
});

describe("ThreadProgress", () => {
  // CP-F12: the state word is said once; the line under it is the tool, not "Running" again.
  it("says running once and shows the tool the run is in instead", () => {
    const { container, rerender } = render(<ThreadProgress running status="running" subagents={[]} labels={labels} />);
    expect(screen.getAllByText("Running")).toHaveLength(1);
    expect(container.querySelector(".thread-progress-action")).toBeNull();
    rerender(<ThreadProgress running status="running" subagents={[]} now="Now: edit_file · step 4" labels={labels} />);
    expect(container.querySelector(".thread-progress-action")).toHaveTextContent("Now: edit_file · step 4");
    expect(screen.getAllByText(/Now: edit_file/)).toHaveLength(1);
  });

  // INN-05: the subagent count opens a list of them, each a jump to its thread.
  it("jumps to an active subagent's thread from the count", async () => {
    const onOpen = vi.fn();
    render(<ThreadProgress running status="running" subagents={[node("c1", "Map the call sites", "explore"), node("c2", "  ")]} onOpenSubagent={onOpen} labels={labels} />);
    await userEvent.click(screen.getByRole("button", { name: /2 subagents/ }));
    const items = screen.getAllByRole("menuitem");
    expect(items.map((item) => item.textContent)).toEqual(["Map the call sitesexplore", "Unnamed subagent"]);
    await userEvent.click(items[0]);
    expect(onOpen).toHaveBeenCalledWith("c1");
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("keeps the count as text where no thread can be opened", () => {
    render(<ThreadProgress running status="running" subagents={[node("c1", "x")]} labels={labels} />);
    expect(screen.getByText(/1 subagents/)).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });
});
