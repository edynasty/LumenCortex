import { act, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { WorkbenchMode } from "../store/types";
import { ModeStack } from "./ModeStack";
import { useModeFocus } from "./useModeFocus";

/** The shell in miniature: a sidebar slot (aria-hidden while folded, as AppShell does) and the main pane. */
function Shell({ mode, ideSidebarOpen }: { mode: WorkbenchMode; ideSidebarOpen: boolean }) {
  useModeFocus(mode);
  const sidebarOpen = mode === "agents" || ideSidebarOpen;
  return (
    <>
      <div className="sidebar-slot" aria-hidden={!sidebarOpen}>
        <ModeStack mode={mode} agents={<button type="button">threads</button>} ide={<input aria-label="ide search" />} />
      </div>
      <ModeStack mode={mode} focusable agents={<textarea aria-label="composer" />} ide={<button type="button">editor</button>} />
    </>
  );
}

describe("useModeFocus", () => {
  it("returns the caret to where it last was in the workspace coming forward", () => {
    const { rerender } = render(<Shell mode="ide" ideSidebarOpen />);
    act(() => screen.getByRole("textbox", { name: "ide search" }).focus());
    rerender(<Shell mode="agents" ideSidebarOpen />);
    act(() => screen.getByRole("textbox", { name: "composer" }).focus());
    rerender(<Shell mode="ide" ideSidebarOpen />);
    expect(screen.getByRole("textbox", { name: "ide search" })).toHaveFocus();
  });

  // DESIGN.md 6.4: a place in a panel the arriving workspace keeps closed is not a place to return to;
  // the caret goes to that workspace's main pane instead.
  it("does not return the caret into a side bar the arriving workspace keeps folded", () => {
    const { rerender, container } = render(<Shell mode="ide" ideSidebarOpen />);
    act(() => screen.getByRole("textbox", { name: "ide search" }).focus());
    rerender(<Shell mode="ide" ideSidebarOpen={false} />);
    rerender(<Shell mode="agents" ideSidebarOpen={false} />);
    act(() => screen.getByRole("textbox", { name: "composer" }).focus());
    rerender(<Shell mode="ide" ideSidebarOpen={false} />);
    expect(document.activeElement).toBe(container.querySelector('[data-mode-view="ide"][data-mode-main]'));
  });
});
