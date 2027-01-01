import { act, render, renderHook, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { fakeEndpoint } from "../../test/fake-endpoint";
import type { GitStatus } from "../../types";
import type { CheckoutEndpoint } from "./checkout-endpoint";
import { ScmView } from "./ScmView";
import { useCheckoutStatus, type CheckoutStatus } from "./useCheckoutStatus";

const mocks = vi.hoisted(() => ({ gitStatus: vi.fn(), worktreeStatus: vi.fn(), worktreeStage: vi.fn() }));
const PROJECT = fakeEndpoint("", { git: { status: () => mocks.gitStatus() } });
const WORKTREE = fakeEndpoint("/wt/a", { git: { status: () => mocks.worktreeStatus(), stage: (path) => mocks.worktreeStage(path) } });

const labels = copy.en;
const ONE_CHANGE: GitStatus = { files: [{ path: "src/a.ts", index: " ", worktree: "M" }] };

function setup(workspace = "/repo", endpoint: CheckoutEndpoint = PROJECT) {
  return renderHook(({ workspace: ws, endpoint: at }: { workspace: string; endpoint: CheckoutEndpoint }) => useCheckoutStatus(ws, at, true), { initialProps: { workspace, endpoint } });
}

describe("useCheckoutStatus", () => {
  beforeEach(() => {
    mocks.gitStatus.mockReset();
    mocks.worktreeStatus.mockReset();
    mocks.worktreeStage.mockReset();
  });

  // M1S3-IR-O2, decision: a failed re-read keeps the last good status, marked stale (VS Code), so
  // decorations, the activity bar's count and the diff editor's Stage button do not vanish.
  it("keeps the last good status, marked stale, when a re-read fails", async () => {
    mocks.gitStatus.mockResolvedValueOnce(ONE_CHANGE);
    const { result } = setup();
    await act(async () => {});
    expect(result.current.status).toEqual(ONE_CHANGE);
    expect(result.current.stale).toBe(false);

    mocks.gitStatus.mockRejectedValueOnce(new Error("git: index.lock"));
    await act(() => result.current.refresh());
    expect(result.current.status).toEqual(ONE_CHANGE);
    expect(result.current.error).toBe("git: index.lock");
    expect(result.current.stale).toBe(true);
    expect(result.current.decorations.files.get("src/a.ts")).toBeDefined();

    mocks.gitStatus.mockResolvedValueOnce({ files: [] });
    await act(() => result.current.refresh());
    expect(result.current.status).toEqual({ files: [] });
    expect(result.current.error).toBe("");
    expect(result.current.stale).toBe(false);
  });

  it("never shows another checkout's status: a project switch clears it, stale or not", async () => {
    mocks.gitStatus.mockResolvedValueOnce(ONE_CHANGE);
    const { result, rerender } = setup("/a");
    await act(async () => {});
    mocks.gitStatus.mockRejectedValueOnce(new Error("gone"));
    await act(() => result.current.refresh());
    expect(result.current.stale).toBe(true);

    mocks.gitStatus.mockReturnValueOnce(new Promise(() => {}));
    rerender({ workspace: "/b", endpoint: PROJECT });
    expect(result.current.status).toBeNull();
    expect(result.current.error).toBe("");
    expect(result.current.stale).toBe(false);
    expect(result.current.decorations.files.size).toBe(0);
  });

  it("reports a first read that fails as an error with no status", async () => {
    mocks.gitStatus.mockRejectedValueOnce(new Error("not a repository"));
    const { result } = setup();
    await act(async () => {});
    expect(result.current.status).toBeNull();
    expect(result.current.error).toBe("not a repository");
    expect(result.current.stale).toBe(false);
  });

  it("D-04: a started status read cannot publish its answer after switching checkout", async () => {
    const { promise, resolve } = Promise.withResolvers<GitStatus>();
    mocks.worktreeStatus.mockReturnValueOnce(promise);
    mocks.gitStatus.mockResolvedValueOnce({ files: [] });
    const { result, rerender } = setup("/repo", WORKTREE);
    await waitFor(() => expect(mocks.worktreeStatus).toHaveBeenCalledOnce());
    rerender({ workspace: "/repo", endpoint: PROJECT });
    await waitFor(() => expect(result.current.status).toEqual({ files: [] }));
    const revision = result.current.revision;
    await act(async () => { resolve(ONE_CHANGE); });
    expect(result.current.status).toEqual({ files: [] });
    expect(result.current.revision).toBe(revision);
  });

  it("D-04: does not read the endpoint from a refresh retained after unmount", async () => {
    mocks.gitStatus.mockResolvedValue(ONE_CHANGE);
    const { result, unmount } = setup();
    await waitFor(() => expect(result.current.status).toEqual(ONE_CHANGE));
    const refresh = result.current.refresh;
    unmount();
    await act(async () => { await refresh(); });
    expect(mocks.gitStatus).toHaveBeenCalledTimes(1);
  });

  // INN-TETHER: another checkout of the same project starts empty and is read through its own calls,
  // so the project checkout's changes never show as the worktree's (or the reverse).
  it("reads another checkout through its calls and never shows the previous checkout's status", async () => {
    mocks.gitStatus.mockResolvedValueOnce(ONE_CHANGE);
    const { result, rerender } = setup("/repo", PROJECT);
    await act(async () => {});
    expect(result.current.status).toEqual(ONE_CHANGE);

    let answer: (status: GitStatus) => void = () => {};
    mocks.worktreeStatus.mockReturnValueOnce(new Promise<GitStatus>((resolve) => { answer = resolve; }));
    rerender({ workspace: "/repo", endpoint: WORKTREE });
    expect(result.current.status).toBeNull();
    expect(result.current.decorations.files.size).toBe(0);
    await act(async () => answer({ files: [] }));
    expect(mocks.worktreeStatus).toHaveBeenCalledOnce();
    expect(result.current.status).toEqual({ files: [] });
  });
});

describe("ScmView over a stale status", () => {
  beforeEach(() => {
    mocks.gitStatus.mockReset();
    mocks.worktreeStatus.mockReset();
    mocks.worktreeStage.mockReset();
  });
  const checkout = (over: Partial<CheckoutStatus>): CheckoutStatus => {
    const base = renderHook(() => useCheckoutStatus("", PROJECT, false)).result.current;
    return { ...base, ...over };
  };

  it("shows the error, says it is the last status read, and keeps the lists", async () => {
    mocks.gitStatus.mockResolvedValueOnce(ONE_CHANGE).mockRejectedValueOnce(new Error("git: index.lock"));
    const { result } = setup();
    await act(async () => {});
    await act(() => result.current.refresh());
    render(<ScmView checkout={result.current} git={PROJECT.git} labels={labels} focusRequest={0} activeChange={null} onOpenChange={() => {}} onOpenFile={() => {}} />);
    expect(screen.getByRole("alert")).toHaveTextContent(labels.scmCheckoutReadError);
    expect(screen.getByText(labels.ideScmStale)).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: labels.commitPlaceholder })).toBeInTheDocument();
    expect(screen.getByTitle("src/a.ts")).toBeInTheDocument();
  });

  it("shows only the error when there is no status to fall back on", () => {
    render(<ScmView checkout={checkout({ error: "no repo" })} git={PROJECT.git} labels={labels} focusRequest={0} activeChange={null} onOpenChange={() => {}} onOpenFile={() => {}} />);
    expect(screen.getByRole("alert")).toHaveTextContent(labels.scmCheckoutReadError);
    expect(document.querySelector(".ide-scm-stale")).toBeNull();
    expect(screen.queryByRole("textbox", { name: labels.commitPlaceholder })).toBeNull();
  });

  it("D-04: a late Stage settlement refreshes the checkout in front, not the original worktree", async () => {
    const projectChange = { files: [{ path: "project.ts", index: " ", worktree: "M" }] } satisfies GitStatus;
    const projectRefresh = { files: [{ path: "current.ts", index: " ", worktree: "M" }] } satisfies GitStatus;
    mocks.gitStatus.mockResolvedValueOnce(projectChange).mockResolvedValueOnce(projectRefresh);
    mocks.worktreeStatus.mockResolvedValue(ONE_CHANGE);
    const { promise, resolve } = Promise.withResolvers<unknown>();
    mocks.worktreeStage.mockReturnValueOnce(promise);
    function View({ endpoint }: { endpoint: CheckoutEndpoint }) {
      const status = useCheckoutStatus("/repo", endpoint, true);
      return <ScmView checkout={status} git={endpoint.git} labels={labels} focusRequest={0} activeChange={null} onOpenChange={() => {}} onOpenFile={() => {}} />;
    }
    const { rerender } = render(<View endpoint={WORKTREE} />);
    await screen.findByTitle("src/a.ts");
    await act(async () => screen.getAllByRole("button", { name: labels.stage })[0].click());
    expect(mocks.worktreeStage).toHaveBeenCalledExactlyOnceWith("src/a.ts");

    rerender(<View endpoint={PROJECT} />);
    await screen.findByTitle("project.ts");
    await act(async () => { resolve({ ok: true }); });
    expect(mocks.worktreeStatus).toHaveBeenCalledTimes(1);
    expect(mocks.gitStatus).toHaveBeenCalledTimes(2);
    expect(screen.queryByTitle("src/a.ts")).toBeNull();
    expect(screen.getByTitle("current.ts")).toBeInTheDocument();
    expect(mocks.worktreeStage).toHaveBeenCalledTimes(1);
  });

  // The checkout the command center names is the one Stage writes to.
  it("stages in the checkout the status was read from", async () => {
    mocks.worktreeStatus.mockResolvedValue(ONE_CHANGE);
    mocks.worktreeStage.mockResolvedValue({ ok: true });
    const { result } = setup("/repo", WORKTREE);
    await act(async () => {});
    render(<ScmView checkout={result.current} git={WORKTREE.git} labels={labels} focusRequest={0} activeChange={null} onOpenChange={() => {}} onOpenFile={() => {}} />);
    await act(async () => screen.getAllByRole("button", { name: labels.stage })[0].click());
    expect(mocks.worktreeStage).toHaveBeenCalledWith("src/a.ts");
    expect(mocks.gitStatus).not.toHaveBeenCalled();
  });
});
