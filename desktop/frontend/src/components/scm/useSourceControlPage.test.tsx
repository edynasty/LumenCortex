import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Session } from "../../types";
import { copy, type AppCopy } from "../../lib/i18n/app-copy";
import { changesCopy } from "../changes/changes-copy";
import { useSourceControlPage } from "./useSourceControlPage";

const mocks = vi.hoisted(() => ({
  gitStatus: vi.fn(),
  gitDiff: vi.fn(),
  inspectSessionWorktree: vi.fn(),
  sessionRuntime: vi.fn(),
  sessionGitStatus: vi.fn(),
  sessionGitDiff: vi.fn(),
  sessionReadWorkspaceFile: vi.fn(),
  worktreeConflicts: vi.fn(),
  worktreeHandoffPlan: vi.fn(),
  applySessionWorktree: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks, onRuntimeEvent: () => () => undefined }));

const labels: AppCopy = copy["zh-CN"];

const worktreeSession: Session = {
  id: "s-wt",
  createdAt: "2026-09-22T01:00:00.000Z",
  updatedAt: "2026-09-22T01:20:00.000Z",
  status: "completed",
  goal: "Provider settings refactor",
  runtime: { kind: "worktree", branch: "lumencortex/s-wt" },
};

const worktreeRuntime = { kind: "worktree" as const, path: "", branch: "lumencortex/s-wt", base: "main", head: "98ab42f" };

const localSession: Session = {
  id: "s-local",
  createdAt: "2026-09-22T01:30:00.000Z",
  updatedAt: "2026-09-22T01:40:00.000Z",
  status: "completed",
  goal: "Local chat",
};

const sessions = [worktreeSession, localSession];

const mainFiles = [
  { path: "docs/architecture.md", index: "M", worktree: " " },
  { path: "frontend/src/styles/tokens.css", index: " ", worktree: "M" },
];

const inspection = {
  sessionId: "s-wt",
  role: "owner" as const,
  owner: "s-wt",
  path: "/demo/.lumencortex-worktrees/s-wt",
  branch: "lumencortex/s-wt",
  exists: true,
  registered: true,
  branchExists: true,
  head: "98ab42f",
  targetHead: "0f6c33a",
  dirtyFiles: [],
  unappliedCommits: ["98ab42f Split provider settings controller", "71c0e3d Add scope merge tests"],
};

const plan = {
  sessionId: "s-wt",
  runtime: { kind: "worktree" as const, path: "/demo/.lumencortex-worktrees/s-wt", branch: "lumencortex/s-wt" },
  targetBranch: "main",
  targetHead: "0f6c33a",
  sourceHead: "98ab42f",
  commits: ["98ab42f Split provider settings controller", "71c0e3d Add scope merge tests"],
  sourceFiles: [],
  targetFiles: [],
  overlappingFiles: [],
  sourceDirty: false,
  targetDirty: false,
  canApply: true,
};

beforeEach(() => {
  vi.clearAllMocks();
  mocks.gitStatus.mockResolvedValue({ files: mainFiles });
  mocks.gitDiff.mockResolvedValue({ path: "docs/architecture.md", content: "@@ -1 +1 @@\n-old\n+new", bytes: 30, truncated: false, staged: false });
  mocks.inspectSessionWorktree.mockResolvedValue(inspection);
  mocks.sessionRuntime.mockResolvedValue(worktreeRuntime);
  mocks.sessionGitStatus.mockResolvedValue({ files: mainFiles });
  mocks.sessionGitDiff.mockResolvedValue({ path: "docs/architecture.md", content: "@@ -1 +1 @@\n-old\n+new", bytes: 30, truncated: false, staged: false });
  mocks.sessionReadWorkspaceFile.mockResolvedValue({});
  mocks.worktreeConflicts.mockResolvedValue({ conflicts: [], incomplete: false });
  mocks.worktreeHandoffPlan.mockResolvedValue(plan);
  mocks.applySessionWorktree.mockResolvedValue({ plan, action: { output: "Fast-forwarded main to 98ab42f", truncated: false }, targetHead: "98ab42f" });
});

type HostProps = {
  enabled?: boolean;
  checkout?: "main" | string;
  activeRunIds?: ReadonlySet<string>;
  onSelectCheckout?: (checkout: "main" | string) => void;
};

const NO_RUNS: ReadonlySet<string> = new Set();

function Host({ enabled = true, checkout = "main", activeRunIds = NO_RUNS, onSelectCheckout = vi.fn() }: HostProps) {
  return useSourceControlPage({
    enabled,
    workspace: "/demo/Projects/LumenCortex",
    sessions,
    activeRunIds,
    checkout,
    labels,
    onSelectCheckout,
    onOpenThread: vi.fn(),
    onCleanupWorktree: vi.fn(),
  });
}

const row = (name: RegExp) => within(screen.getByRole("navigation", { name: labels.sourceControl })).getByRole("button", { name });

describe("useSourceControlPage", () => {
  it("does not present an empty partial status as clean", async () => {
    mocks.gitStatus.mockResolvedValue({ files: [], incomplete: true });
    mocks.worktreeConflicts.mockResolvedValue({ conflicts: [], incomplete: true });
    render(<Host />);
    expect(await screen.findByText(labels.gitStatusIncomplete)).toBeInTheDocument();
    expect(await screen.findByText(labels.worktreeConflictsIncomplete)).toBeInTheDocument();
    expect(screen.queryByText(changesCopy(labels).empty)).not.toBeInTheDocument();
  });

  it("shows what the project's checkout changed, and how much in its row", async () => {
    const { container } = render(<Host />);

    await waitFor(() => expect(container.querySelector("[data-path='docs/architecture.md']") ?? container.querySelector("[data-path='frontend/src/styles/tokens.css']")).not.toBeNull());
    // Only what is not staged yet is in front; the row counts every changed file.
    expect(container.querySelector("[data-path='docs/architecture.md']")).toBeNull();
    expect(row(/LumenCortex/)).toHaveTextContent("2");
    expect(mocks.sessionGitStatus).not.toHaveBeenCalled();
  });

  it("keeps worktree read failures on Source Control and allows retry", async () => {
    mocks.inspectSessionWorktree.mockRejectedValueOnce(new Error("temporary inspection failure"));
    render(<Host />);

    const warningText = await screen.findByText(labels.scmWorktreeReadError);
    const warning = warningText.closest('[role="status"]');
    expect(warning).not.toBeNull();
    await userEvent.click(within(warning as HTMLElement).getByRole("button", { name: labels.retry }));
    await waitFor(() => expect(screen.queryByText(labels.scmWorktreeReadError)).not.toBeInTheDocument());
  });

  it("says that the project's Git status cannot be read, and counts nothing", async () => {
    mocks.gitStatus.mockRejectedValue(new Error("not a git repository"));
    render(<Host />);

    expect(await screen.findByText(labels.scmCheckoutReadError)).toBeInTheDocument();
    expect(within(row(/LumenCortex/)).queryByRole("img")).toBeNull();
  });

  it("selects a worktree row through onSelectCheckout", async () => {
    const onSelectCheckout = vi.fn();
    render(<Host onSelectCheckout={onSelectCheckout} />);

    await userEvent.click(row(/lumencortex\/s-wt/));
    expect(onSelectCheckout).toHaveBeenCalledWith("s-wt");
  });

  it("shows the project's checkout when the worktree that was open is gone", async () => {
    render(<Host checkout="s-removed" />);

    expect(row(/LumenCortex/)).toHaveAttribute("aria-current", "page");
    expect(await screen.findByText("/demo/Projects/LumenCortex")).toBeInTheDocument();
  });

  it("reads Core only while it is in front, and again when the window comes back", async () => {
    const { container, rerender } = render(<Host enabled={false} />);
    expect(container).toBeEmptyDOMElement();
    expect(mocks.gitStatus).not.toHaveBeenCalled();
    expect(mocks.inspectSessionWorktree).not.toHaveBeenCalled();

    rerender(<Host />);
    await waitFor(() => expect(mocks.inspectSessionWorktree).toHaveBeenCalledTimes(1));
    await act(async () => { window.dispatchEvent(new Event("focus")); });
    expect(mocks.inspectSessionWorktree).toHaveBeenCalledTimes(2);

    rerender(<Host enabled={false} />);
    await act(async () => { window.dispatchEvent(new Event("focus")); });
    expect(mocks.inspectSessionWorktree).toHaveBeenCalledTimes(2);
  });

  it("names the files another checkout changed too, for the checkout they are in", async () => {
    mocks.worktreeConflicts.mockResolvedValue({
      conflicts: [
        { path: "shared.go", owners: [{ kind: "local" }, { kind: "session", sessionId: "s-wt" }] },
        { path: "elsewhere.go", owners: [{ kind: "session", sessionId: "s-a" }, { kind: "session", sessionId: "s-b" }] },
      ],
      incomplete: false,
    });
    const { rerender } = render(<Host />);
    expect(await screen.findByText("shared.go")).toBeInTheDocument();
    expect(screen.queryByText("elsewhere.go")).toBeNull();
    rerender(<Host checkout="s-wt" />);
    expect(await screen.findByText("shared.go")).toBeInTheDocument();
    expect(screen.queryByText("elsewhere.go")).toBeNull();
  });

  it("offers handoff after a commit made while another window was in front", async () => {
    mocks.worktreeHandoffPlan.mockResolvedValueOnce({ ...plan, commits: [], canApply: false });
    render(<Host checkout="s-wt" />);
    await waitFor(() => expect(mocks.worktreeHandoffPlan).toHaveBeenCalledWith("s-wt"));
    expect(screen.queryByRole("region", { name: labels.handoffTitle })).toBeNull();
    await act(async () => { window.dispatchEvent(new Event("focus")); });
    const handoff = await screen.findByRole("region", { name: labels.handoffTitle });
    expect(within(handoff).getByRole("button", { name: labels.handoffApply })).toBeEnabled();
  });

  it("shows Core's inspection and applies through applySessionWorktree", async () => {
    render(<Host checkout="s-wt" />);

    expect(screen.getByRole("heading", { name: "lumencortex/s-wt" })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("radio", { name: new RegExp(labels.scmTabCommits) }));
    expect(await screen.findByText("Split provider settings controller")).toBeInTheDocument();
    expect(mocks.inspectSessionWorktree).toHaveBeenCalledWith("s-wt");

    // Apply confirms first, then calls Core.
    const handoff = await screen.findByRole("region", { name: labels.handoffTitle });
    await userEvent.click(within(handoff).getByRole("button", { name: labels.handoffApply }));
    expect(mocks.applySessionWorktree).not.toHaveBeenCalled();
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: labels.handoffApply }));
    await waitFor(() => expect(mocks.applySessionWorktree).toHaveBeenCalledTimes(1));
  });

  it("offers no Apply on a borrowed worktree, though Core's plan still says it can", async () => {
    mocks.inspectSessionWorktree.mockResolvedValue({ ...inspection, role: "borrower", owner: "s-owner" });
    render(<Host checkout="s-wt" />);

    expect(await screen.findByText(labels.scmBorrowerNote)).toBeInTheDocument();
    // The plan landed (the strip says what Core reports); the button is withheld because Apply refuses it.
    expect(await screen.findByText(labels.handoffReady)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: labels.handoffApply })).toBeNull();
  });

  it("offers neither Apply nor a commit while the agent works in the worktree", async () => {
    render(<Host checkout="s-wt" activeRunIds={new Set(["s-wt"])} />);

    expect(await screen.findByText(labels.scmRunningNote)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: labels.handoffApply })).toBeDisabled();
    expect(screen.queryByRole("textbox", { name: labels.commitPlaceholder })).toBeNull();
  });
});
