import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { DirListing } from "../../types";
import { FilesPanel } from "./FilesPanel";

const mocks = vi.hoisted(() => ({
  listDir: vi.fn(),
  revealInFinder: vi.fn(),
  writeLeases: vi.fn(),
  releaseWriteLease: vi.fn(),
}));
const events = vi.hoisted(() => ({ listeners: new Set<(event: unknown) => void>() }));

vi.mock("../../lib/bridge", () => ({
  bridge: mocks,
  onRuntimeEvent: (listener: (event: unknown) => void) => {
    events.listeners.add(listener);
    return () => events.listeners.delete(listener);
  },
}));

const labels = copy.en;

const root: DirListing = {
  path: "",
  truncated: false,
  entries: [
    { name: "src", path: "src", kind: "dir", size: 64 },
    { name: "docs", path: "docs", kind: "dir", size: 64 },
    { name: ".env", path: ".env", kind: "file", size: 12 },
    { name: "README.md", path: "README.md", kind: "file", size: 120 },
  ],
};

const src: DirListing = {
  path: "src",
  truncated: false,
  entries: [
    { name: "nested", path: "src/nested", kind: "dir", size: 64 },
    { name: "App.tsx", path: "src/App.tsx", kind: "file", size: 900 },
  ],
};

const nested: DirListing = {
  path: "src/nested",
  truncated: false,
  entries: [{ name: "deep.ts", path: "src/nested/deep.ts", kind: "file", size: 40 }],
};

function panel() {
  return <FilesPanel workspace="/Users/demo/project" workspaceOpen editsHere={(sessionId) => sessionId !== "s-worktree"} labels={labels} />;
}

function rowNames(container: HTMLElement): string[] {
  return Array.from(container.querySelectorAll(".file-row-name")).map((node) => node.textContent ?? "");
}

describe("FilesPanel", () => {
  beforeEach(() => {
    for (const mock of Object.values(mocks)) mock.mockReset();
    mocks.listDir.mockImplementation(async (path: string) => {
      if (path === "src") return src;
      if (path === "src/nested") return nested;
      if (path === "docs") return { path: "docs", entries: [], truncated: false };
      return root;
    });
    mocks.revealInFinder.mockResolvedValue(undefined);
    mocks.writeLeases.mockResolvedValue([]);
    events.listeners.clear();
  });

  it("shows Core's order, including dotfiles, and expands a directory one level at a time", async () => {
    const { container } = render(panel());
    await screen.findByText("README.md");
    // Core orders directories first, then names case-insensitively.
    expect(rowNames(container)).toEqual(["src", "docs", ".env", "README.md"]);
    expect(mocks.listDir).toHaveBeenCalledWith("");

    await userEvent.click(screen.getByRole("button", { name: /src/ }));
    await screen.findByText("App.tsx");
    expect(mocks.listDir).toHaveBeenCalledWith("src");
    expect(rowNames(container)).toEqual(["src", "nested", "App.tsx", "docs", ".env", "README.md"]);

    await userEvent.click(screen.getByRole("button", { name: /nested/ }));
    await screen.findByText("deep.ts");
    expect(mocks.listDir).toHaveBeenCalledWith("src/nested");

    // Collapsing the root directory hides its children and keeps them cached.
    await userEvent.click(screen.getByRole("button", { name: /src/ }));
    await waitFor(() => expect(screen.queryByText("App.tsx")).not.toBeInTheDocument());
    await userEvent.click(screen.getByRole("button", { name: /src/ }));
    await screen.findByText("App.tsx");
    expect(mocks.listDir).toHaveBeenCalledTimes(3);
  });

  it("copies the workspace-relative path and confirms it on the row", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    render(panel());
    await screen.findByText("README.md");

    const row = screen.getByText("README.md").closest(".file-row") as HTMLElement;
    await userEvent.click(within(row).getByRole("button", { name: labels.filesCopyPath }));

    expect(writeText).toHaveBeenCalledWith("README.md");
    await waitFor(() => expect(within(row).getByRole("button", { name: labels.filesCopied })).toBeInTheDocument());
  });

  it("reveals a row in the Finder through the bridge", async () => {
    render(panel());
    await screen.findByText("README.md");
    const row = screen.getByText("README.md").closest(".file-row") as HTMLElement;
    await userEvent.click(within(row).getByRole("button", { name: labels.filesReveal }));
    expect(mocks.revealInFinder).toHaveBeenCalledWith("README.md");
  });

  // CP-F09: a file of the project checkout opens in the IDE; a directory has nothing to open.
  it("opens a file in the IDE from its row, and offers nothing on a directory", async () => {
    const onOpenFile = vi.fn();
    render(<FilesPanel workspace="/Users/demo/project" workspaceOpen editsHere={() => true} labels={labels} onOpenFile={onOpenFile} />);
    await screen.findByText("README.md");
    const row = screen.getByText("README.md").closest(".file-row") as HTMLElement;
    await userEvent.click(within(row).getByRole("button", { name: labels.filesOpenInIde }));
    expect(onOpenFile).toHaveBeenCalledWith("README.md");
    const dir = screen.getByText("src").closest(".file-row") as HTMLElement;
    expect(within(dir).queryByRole("button", { name: labels.filesOpenInIde })).toBeNull();
  });

  it("says when Core truncated the listing", async () => {
    mocks.listDir.mockResolvedValue({ ...root, truncated: true });
    render(panel());
    expect(await screen.findByText(labels.filesTruncated)).toBeInTheDocument();
  });

  it("refreshes the root and every open branch", async () => {
    render(panel());
    await screen.findByText("README.md");
    await userEvent.click(screen.getByRole("button", { name: /src/ }));
    await screen.findByText("App.tsx");
    const before = mocks.listDir.mock.calls.length;

    await userEvent.click(screen.getByRole("button", { name: labels.filesRefresh }));
    await waitFor(() => expect(mocks.listDir.mock.calls.length).toBeGreaterThan(before));
    expect(mocks.listDir).toHaveBeenCalledWith("");
    expect(mocks.listDir).toHaveBeenCalledWith("src");
  });

  it("shows a failed root read as the area's banner, never Core's raw text, and retries", async () => {
    mocks.listDir.mockRejectedValueOnce(new Error("open /Users/demo/repo: permission denied"));
    render(panel());
    expect(await screen.findByRole("status")).toHaveTextContent(labels.regionDenied);
    expect(screen.queryByText(/demo\/repo/)).toBeNull();
    await userEvent.setup().click(screen.getByRole("button", { name: labels.regionRetry }));
    expect(await screen.findByText("README.md")).toBeInTheDocument();
    expect(screen.queryByText(labels.regionDenied)).toBeNull();
  });

  it("marks a failed subdirectory in place by its kind", async () => {
    render(panel());
    mocks.listDir.mockImplementation(async (path: string) => {
      if (path === "src") throw new Error("read /Users/demo/repo/src: input/output error");
      return root;
    });
    await userEvent.click(await screen.findByRole("button", { name: /src/ }));
    expect(await screen.findByText(`${labels.filesError}: ${labels.regionLoadFailed}`)).toBeInTheDocument();
    expect(screen.queryByText(/input\/output/)).toBeNull();
  });

  it("asks for a project when none is open", () => {
    render(<FilesPanel workspace="" workspaceOpen={false} editsHere={() => true} labels={labels} />);
    expect(screen.getByText(labels.filesNoWorkspace)).toBeInTheDocument();
    expect(mocks.listDir).not.toHaveBeenCalled();
  });

  it("marks a file under a directory lease and a refused write, read-only", async () => {
    const expires = new Date(Date.now() + 5 * 60_000).toISOString();
    mocks.writeLeases.mockResolvedValue([
      { root: "/Users/demo/project", target: "/Users/demo/project/src", holder: "s-42", prefix: true, acquiredAt: "", expires },
      { root: "/elsewhere", target: "/elsewhere/x.go", holder: "s-7", prefix: false, acquiredAt: "", expires },
    ]);
    const user = userEvent.setup();
    const { container } = render(panel());
    const list = await screen.findByRole("region", { name: labels.filesLeasesTitle });
    // Both leases are listed; the other workspace's keeps its absolute target.
    expect(within(list).getByText("src/")).toBeInTheDocument();
    expect(within(list).getByText("/elsewhere/x.go")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "src" }));
    await screen.findByText("App.tsx");
    const appRow = screen.getByText("App.tsx").closest(".file-row") as HTMLElement;
    expect(within(appRow).getByRole("img", { name: /held by s-42 · 5m left/ })).toBeInTheDocument();
    const readmeRow = screen.getByText("README.md").closest(".file-row") as HTMLElement;
    expect(within(readmeRow).queryByRole("img")).toBeNull();

    await act(async () => events.listeners.forEach((listener) => listener({ type: "edit.conflict", sessionId: "s-1", data: { path: "README.md", code: "lease_held", holder: "s-42" } })));
    expect(within(readmeRow).getByRole("img", { name: /lease_held/ })).toBeInTheDocument();
    expect(mocks.writeLeases).toHaveBeenCalledTimes(2);
    await act(async () => events.listeners.forEach((listener) => listener({ type: "edit.committed", sessionId: "s-1", data: { path: "README.md", newRev: "r2" } })));
    expect(within(readmeRow).queryByRole("img")).toBeNull();

    // DTI-R-02: a worktree session's refused write names a path in its worktree, not in this tree.
    await act(async () => events.listeners.forEach((listener) => listener({ type: "edit.conflict", sessionId: "s-worktree", data: { path: "README.md", code: "stale_revision" } })));
    expect(within(readmeRow).queryByRole("img")).toBeNull();

    // Nothing on the page writes a lease.
    expect(container.querySelector("button[aria-label*='Release' i]")).toBeNull();
    expect(mocks.releaseWriteLease).not.toHaveBeenCalled();
  });

  it("shows a failed lease read as the area's banner, never Core's raw text, and retries", async () => {
    mocks.writeLeases.mockRejectedValueOnce(new Error("open /Users/demo/.lumencortex/leases: permission denied"));
    render(panel());
    expect(await screen.findByRole("status")).toHaveTextContent(labels.regionDenied);
    expect(screen.queryByText(/leases: permission/)).toBeNull();
    await userEvent.setup().click(screen.getByRole("button", { name: labels.regionRetry }));
    await waitFor(() => expect(screen.queryByText(labels.regionDenied)).toBeNull());
  });
});
