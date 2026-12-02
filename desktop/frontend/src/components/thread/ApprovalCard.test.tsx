import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { WorkflowGateSummary, WorkflowSummary } from "../../types";
import { ApprovalCard } from "./ApprovalCard";

const labels = { approve: "Approve", continue: "Approve and continue" };

function summary(gates: Pick<WorkflowGateSummary, "id" | "title">[]): WorkflowSummary {
  return {
    id: "wf",
    title: "Workflow",
    currentAction: "apply",
    currentTitle: "Apply",
    terminal: false,
    status: "waiting_gate",
    canFinish: false,
    revision: "tv1",
    pendingGates: gates.map((gate) => ({ ...gate, type: "human", description: "" })),
  };
}

describe("ApprovalCard", () => {
  it("says Approve and continue when approving the only human gate continues the run", () => {
    render(<ApprovalCard summary={summary([{ id: "a", title: "Apply 0007" }])} busy={false} approveLabels={labels} titleLabel="Approval required" onApprove={vi.fn()} />);
    expect(screen.getByRole("button", { name: labels.continue })).toBeInTheDocument();
  });

  // module-2-agents DESIGN §6, the inbox's rule (useGateApprovals' `more`): while another human gate is
  // pending, approving one leaves the run stopped (approveGateAndContinue starts it only when none is
  // left), whichever of the two is approved first.
  it("says Approve on every gate while more than one is pending", () => {
    render(
      <ApprovalCard
        summary={summary([
          { id: "a", title: "Apply 0007" },
          { id: "b", title: "Publish release notes" },
        ])}
        busy={false}
        approveLabels={labels}
        titleLabel="Approval required"
        onApprove={vi.fn()}
      />,
    );
    const buttons = screen.getAllByRole("button");
    expect(buttons.map((button) => button.textContent)).toEqual([labels.approve, labels.approve]);
  });
});
