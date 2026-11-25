import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { WorkbenchMode } from "../../workbench/store/types";
import { useTerminalDock } from "./useTerminalDock";

function button(name: string) {
  const element = document.createElement("button");
  element.textContent = name;
  document.body.append(element);
  return element;
}

describe("useTerminalDock", () => {
  beforeEach(() => {
    vi.spyOn(window, "requestAnimationFrame").mockImplementation((callback) => {
      callback(0);
      return 0;
    });
  });
  afterEach(() => {
    vi.restoreAllMocks();
    document.body.replaceChildren();
  });

  it("keeps one terminal and each workspace's own open state", () => {
    const { result, rerender } = renderHook(({ mode }: { mode: WorkbenchMode }) => useTerminalDock(mode), { initialProps: { mode: "agents" as WorkbenchMode } });
    act(() => result.current.setOpen(true));
    expect(result.current).toMatchObject({ open: true, mounted: true, focusRequest: 1 });
    rerender({ mode: "ide" });
    expect(result.current).toMatchObject({ open: false, mounted: true, focusRequest: 1 });
  });

  // Each workspace opens and closes its own panel, so each returns focus to where it was in that
  // workspace: closing in Agents must not depend on what the IDE's panel did meanwhile.
  it("returns focus, on close, to where it was when that workspace opened its panel", () => {
    const composer = button("composer");
    const explorer = button("explorer");
    const { result, rerender } = renderHook(({ mode }: { mode: WorkbenchMode }) => useTerminalDock(mode), { initialProps: { mode: "agents" as WorkbenchMode } });
    composer.focus();
    act(() => result.current.setOpen(true));
    rerender({ mode: "ide" });
    explorer.focus();
    act(() => result.current.setOpen(true));
    act(() => result.current.setOpen(false));
    expect(explorer).toHaveFocus();
    rerender({ mode: "agents" });
    explorer.blur();
    act(() => result.current.setOpen(false));
    expect(composer).toHaveFocus();
  });
});
