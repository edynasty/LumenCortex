import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { Change } from "../../workbench/ide/git-status";
import type { GitEndpoint } from "../review/useReviewState";
import { ScmView } from "./ScmView";
import type { CheckoutStatus } from "./useCheckoutStatus";

const labels = copy.en;
const change = (path: string, scope: Change["scope"], tone: Change["tone"] = "modified"): Change => ({ path, scope, tone, letter: "M" });

function setup(staged: Change[], unstaged: Change[], stage = vi.fn().mockResolvedValue({}), unstage = vi.fn().mockResolvedValue({}), incomplete = false) {
  const refresh = vi.fn().mockResolvedValue(undefined);
  const checkout = { status: { files: [], incomplete }, error: "", stale: false, loading: false, revision: 1, changes: { staged, unstaged }, refresh } as unknown as CheckoutStatus;
  const git = { stage, unstage } as unknown as GitEndpoint;
  render(<ScmView checkout={checkout} git={git} labels={labels} focusRequest={0} activeChange={null} onOpenChange={() => {}} onOpenFile={() => {}} />);
  return { stage, unstage, refresh };
}

const section = (title: string, count: number) => screen.getByRole("group", { name: `${title} (${count})` });

describe("ScmView bulk actions (CP-F09)", () => {
  it("does not show a clean worktree when the Host's empty result was incomplete", () => {
    setup([], [], undefined, undefined, true);
    expect(screen.getByRole("status")).toHaveTextContent(labels.gitStatusIncomplete);
    expect(screen.queryByText(labels.ideScmClean)).not.toBeInTheDocument();
  });
  it("stages every listed change but a conflict, one Core call each, then reads the status again", async () => {
    const { stage, refresh } = setup([], [change("a.go", "worktree"), change("b.go", "worktree", "untracked"), change("c.go", "worktree", "conflict")]);
    await act(async () => { fireEvent.click(within(section(labels.ideScmChanges, 3)).getByRole("button", { name: labels.ideScmStageAll })); });
    expect(stage.mock.calls.map(([path]) => path)).toEqual(["a.go", "b.go"]);
    expect(refresh).toHaveBeenCalled();
  });

  it("unstages every staged change, and stops at the first refusal with Core's reason", async () => {
    const unstage = vi.fn().mockResolvedValueOnce({}).mockRejectedValueOnce(new Error("index.lock exists"));
    setup([change("a.go", "staged"), change("b.go", "staged"), change("c.go", "staged")], [], undefined, unstage);
    await act(async () => { fireEvent.click(within(section(labels.ideScmStaged, 3)).getByRole("button", { name: labels.ideScmUnstageAll })); });
    expect(unstage.mock.calls.map(([path]) => path)).toEqual(["a.go", "b.go"]);
    expect(screen.getByRole("alert")).toHaveTextContent("index.lock exists");
  });

  it("offers no bulk stage for a section of conflicts only", () => {
    setup([], [change("c.go", "worktree", "conflict")]);
    expect(screen.queryByRole("button", { name: labels.ideScmStageAll })).toBeNull();
  });
});
