import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { fakeEndpoint } from "../../test/fake-endpoint";
import type { DirListing } from "../../types";
import type { CheckoutEndpoint } from "./checkout-endpoint";
import { ExplorerView } from "./ExplorerView";

const mocks = vi.hoisted(() => ({ listDir: vi.fn(), worktreeListDir: vi.fn() }));

const labels = copy.en;
const LISTINGS: Record<string, DirListing> = {
  "": { path: "", entries: [{ name: "src", path: "src", kind: "dir" }, { name: "README.md", path: "README.md", kind: "file" }], truncated: false } as DirListing,
  src: { path: "src", entries: [{ name: "main.ts", path: "src/main.ts", kind: "file" }], truncated: false } as DirListing,
};
const noMarks = { files: new Map(), dirs: new Set<string>() };
const PROJECT = fakeEndpoint("", { listDir: (path) => mocks.listDir(path) });
const WORKTREE = fakeEndpoint("/wt/a", { listDir: (path) => mocks.worktreeListDir(path) });

function view(visible: boolean, activePath: string | null = "src/main.ts", focusRequest = 0, at: CheckoutEndpoint = PROJECT, onUseProjectCheckout = () => {}) {
  return (
    <ExplorerView workspace="/repo" endpoint={at} name="repo" visible={visible} activePath={activePath} decorations={noMarks} labels={labels}
      focusRequest={focusRequest} onOpen={() => {}} onOpenChanges={() => {}} onRetry={() => {}} onUseProjectCheckout={onUseProjectCheckout} />
  );
}

const flush = () => act(async () => { await Promise.resolve(); await Promise.resolve(); });
const folder = () => screen.getByRole("treeitem", { name: /^src/ });

describe("ExplorerView", () => {
  beforeEach(() => {
    mocks.listDir.mockReset();
    mocks.listDir.mockImplementation(async (path: string) => LISTINGS[path]);
    mocks.worktreeListDir.mockReset();
  });

  // The active editor's folders open when that editor becomes active, not every time the view shows
  // again: a folder the person folded stays folded across a view switch or a trip to Agents.
  it("keeps a folder the person folded when the view is shown again", async () => {
    const { rerender } = render(view(true));
    await flush();
    expect(folder()).toHaveAttribute("aria-expanded", "true");
    fireEvent.click(folder());
    expect(folder()).toHaveAttribute("aria-expanded", "false");
    rerender(view(false));
    rerender(view(true));
    await flush();
    expect(folder()).toHaveAttribute("aria-expanded", "false");
  });

  it("still opens the folders above a newly active editor, once the view shows", async () => {
    const { rerender } = render(view(true, null));
    await flush();
    expect(folder()).toHaveAttribute("aria-expanded", "false");
    rerender(view(false, "src/main.ts"));
    rerender(view(true, "src/main.ts"));
    await flush();
    expect(folder()).toHaveAttribute("aria-expanded", "true");
  });

  // ⇧⌘E hands the view one focus request. Before the root listing has arrived (or when it is empty
  // or unreadable) there is no row yet; the tree itself takes the keyboard rather than losing it.
  it("takes the keyboard on a focus request that arrives before any row", async () => {
    mocks.listDir.mockReturnValue(new Promise(() => {}));
    const { rerender } = render(view(true, null));
    rerender(view(true, null, 1));
    expect(screen.getByRole("tree", { name: labels.ideExplorer })).toHaveFocus();
  });

  it("passes the keyboard on to the first row when the listing arrives", async () => {
    let resolve: (listing: DirListing) => void = () => {};
    mocks.listDir.mockImplementation((path: string) => (path === "" ? new Promise<DirListing>((r) => { resolve = r; }) : Promise.resolve(LISTINGS[path])));
    const { rerender } = render(view(true, null));
    rerender(view(true, null, 1));
    await act(async () => resolve(LISTINGS[""]));
    expect(folder()).toHaveFocus();
  });

  it("D-06: refresh rereads visible open branches and defers remembered descendants of folded folders", async () => {
    const listings: Record<string, DirListing> = {
      "": { path: "", truncated: false, entries: [
        { name: "src", path: "src", kind: "dir", size: 0 },
        { name: "docs", path: "docs", kind: "dir", size: 0 },
      ] },
      src: { path: "src", truncated: false, entries: [{ name: "deep", path: "src/deep", kind: "dir", size: 0 }] },
      "src/deep": { path: "src/deep", truncated: false, entries: [{ name: "old.ts", path: "src/deep/old.ts", kind: "file", size: 1 }] },
      docs: { path: "docs", truncated: false, entries: [{ name: "guide.md", path: "docs/guide.md", kind: "file", size: 1 }] },
    };
    mocks.listDir.mockImplementation(async (path: string) => listings[path]);
    render(view(true, "src/deep/old.ts"));
    await flush();
    expect(screen.getByTitle("src/deep/old.ts")).toBeInTheDocument();
    fireEvent.click(screen.getByTitle("docs"));
    await flush();
    expect(screen.getByTitle("docs/guide.md")).toBeInTheDocument();
    fireEvent.click(folder());
    expect(folder()).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByTitle("src/deep/old.ts")).toBeNull();

    mocks.listDir.mockClear();
    fireEvent.click(screen.getByRole("button", { name: labels.filesRefresh }));
    await flush();
    expect(mocks.listDir.mock.calls).toEqual([[""], ["docs"]]);
    expect(screen.getByTitle("docs/guide.md")).toBeInTheDocument();
    expect(folder()).toHaveAttribute("aria-expanded", "false");

    // The hidden listing is read on reopening, not cached by an eager hidden refresh.
    listings["src/deep"] = { path: "src/deep", truncated: false, entries: [{ name: "fresh.ts", path: "src/deep/fresh.ts", kind: "file", size: 1 }] };
    fireEvent.click(folder());
    await flush();
    expect(mocks.listDir.mock.calls).toEqual([[""], ["docs"], ["src"], ["src/deep"]]);
    expect(screen.getByTitle("src/deep")).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByTitle("src/deep/fresh.ts")).toBeInTheDocument();
    expect(screen.queryByTitle("src/deep/old.ts")).toBeNull();
  });

  // INN-TETHER: the tree is the checkout the IDE works on. Another checkout is read from scratch
  // through its own calls; nothing of the previous checkout's tree stays on screen.
  it("reads another checkout's tree through that checkout's calls", async () => {
    mocks.worktreeListDir.mockImplementation(async (path: string) =>
      path === "" ? ({ path: "", entries: [{ name: "only-in-worktree.go", path: "only-in-worktree.go", kind: "file" }], truncated: false } as DirListing) : LISTINGS[path]);
    const { rerender } = render(view(true, null));
    await flush();
    expect(screen.getByRole("treeitem", { name: /^README\.md/ })).toBeInTheDocument();
    rerender(view(true, null, 0, WORKTREE));
    await flush();
    expect(mocks.worktreeListDir).toHaveBeenCalledWith("");
    expect(screen.getByRole("treeitem", { name: /^only-in-worktree\.go/ })).toBeInTheDocument();
    expect(screen.queryByRole("treeitem", { name: /^README\.md/ })).toBeNull();
  });

  // A worktree removed outside LC: the root cannot be read. The view says why and offers a way back.
  it("offers the project checkout when a worktree's root cannot be read", async () => {
    mocks.worktreeListDir.mockRejectedValue(new Error("no such directory"));
    const onUseProjectCheckout = vi.fn();
    render(view(true, null, 0, WORKTREE, onUseProjectCheckout));
    await flush();
    expect(screen.getByRole("alert")).toHaveTextContent("no such directory");
    fireEvent.click(screen.getByRole("button", { name: labels.ideTetherUseProject }));
    expect(onUseProjectCheckout).toHaveBeenCalledOnce();
  });
});
