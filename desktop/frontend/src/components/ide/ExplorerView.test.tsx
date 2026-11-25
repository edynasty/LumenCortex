import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { DirListing } from "../../types";

const mocks = vi.hoisted(() => ({ listDir: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { listDir: mocks.listDir } }));

import { ExplorerView } from "./ExplorerView";

const labels = copy.en;
const LISTINGS: Record<string, DirListing> = {
  "": { path: "", entries: [{ name: "src", path: "src", kind: "dir" }, { name: "README.md", path: "README.md", kind: "file" }], truncated: false } as DirListing,
  src: { path: "src", entries: [{ name: "main.ts", path: "src/main.ts", kind: "file" }], truncated: false } as DirListing,
};
const noMarks = { files: new Map(), dirs: new Set<string>() };

function view(visible: boolean, activePath: string | null = "src/main.ts", focusRequest = 0) {
  return (
    <ExplorerView workspace="/repo" visible={visible} activePath={activePath} decorations={noMarks} labels={labels}
      focusRequest={focusRequest} onOpen={() => {}} onOpenChanges={() => {}} />
  );
}

const flush = () => act(async () => { await Promise.resolve(); await Promise.resolve(); });
const folder = () => screen.getByRole("treeitem", { name: /^src/ });

describe("ExplorerView", () => {
  beforeEach(() => {
    mocks.listDir.mockReset();
    mocks.listDir.mockImplementation(async (path: string) => LISTINGS[path]);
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
});
