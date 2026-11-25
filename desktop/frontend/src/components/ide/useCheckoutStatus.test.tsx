import { act, render, renderHook, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { GitStatus } from "../../types";

const mocks = vi.hoisted(() => ({ gitStatus: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { gitStatus: mocks.gitStatus } }));

import { ScmView } from "./ScmView";
import { useCheckoutStatus, type CheckoutStatus } from "./useCheckoutStatus";

const labels = copy.en;
const ONE_CHANGE: GitStatus = { files: [{ path: "src/a.ts", index: " ", worktree: "M" }] };

function setup(workspace = "/repo") {
  return renderHook(({ workspace: ws }: { workspace: string }) => useCheckoutStatus(ws, true), { initialProps: { workspace } });
}

describe("useCheckoutStatus", () => {
  beforeEach(() => mocks.gitStatus.mockReset());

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
    rerender({ workspace: "/b" });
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
});

describe("ScmView over a stale status", () => {
  const checkout = (over: Partial<CheckoutStatus>): CheckoutStatus => {
    const base = renderHook(() => useCheckoutStatus("", false)).result.current;
    return { ...base, ...over };
  };

  it("shows the error, says it is the last status read, and keeps the lists", async () => {
    mocks.gitStatus.mockResolvedValueOnce(ONE_CHANGE).mockRejectedValueOnce(new Error("git: index.lock"));
    const { result } = setup();
    await act(async () => {});
    await act(() => result.current.refresh());
    render(<ScmView checkout={result.current} labels={labels} focusRequest={0} activeChange={null} onOpenChange={() => {}} onOpenFile={() => {}} />);
    expect(screen.getByRole("alert")).toHaveTextContent(labels.scmCheckoutReadError);
    expect(screen.getByText(labels.ideScmStale)).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: labels.commitPlaceholder })).toBeInTheDocument();
    expect(screen.getByTitle("src/a.ts")).toBeInTheDocument();
  });

  it("shows only the error when there is no status to fall back on", () => {
    render(<ScmView checkout={checkout({ error: "no repo" })} labels={labels} focusRequest={0} activeChange={null} onOpenChange={() => {}} onOpenFile={() => {}} />);
    expect(screen.getByRole("alert")).toHaveTextContent(labels.scmCheckoutReadError);
    expect(document.querySelector(".ide-scm-stale")).toBeNull();
    expect(screen.queryByRole("textbox", { name: labels.commitPlaceholder })).toBeNull();
  });
});
