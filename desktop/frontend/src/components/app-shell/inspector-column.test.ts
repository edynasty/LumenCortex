import { act, renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useInspectorColumn, type InspectorSpec } from "./inspector-column";

const panel: InspectorSpec = { bounds: { min: 320, max: 720, initial: 420 }, dockMin: 1024, label: "Agent panel", resizeLabel: "Resize", remembered: true };
const inspector: InspectorSpec = { ...panel, dockMin: 1240, remembered: undefined };

function column(spec: InspectorSpec, width: number, requested = true) {
  const onOpenChange = vi.fn();
  const hook = renderHook((props: { width: number; scope: string }) => useInspectorColumn({
    available: true, spec, requested, onOpenChange, width: props.width, scope: props.scope,
  }), { initialProps: { width, scope: "ide" } });
  return { ...hook, onOpenChange };
}

describe("the right-hand column", () => {
  it("keeps a remembered preference through a narrow window; there it is a drawer opened on request", () => {
    const { result, rerender, onOpenChange } = column(panel, 900);
    expect(result.current).toMatchObject({ inline: false, drawerOpen: false, showing: false });

    act(() => result.current.setShowing(true));
    expect(result.current).toMatchObject({ inline: false, drawerOpen: true, showing: true });

    // Wide again: the drawer goes and the docked column follows the preference, which nothing changed.
    rerender({ width: 1300, scope: "ide" });
    expect(result.current).toMatchObject({ inline: true, drawerOpen: false });
    rerender({ width: 900, scope: "ide" });
    expect(result.current.drawerOpen).toBe(false);
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  it("closes a remembered drawer when another workspace comes forward, and does not reopen it on return", () => {
    const { result, rerender } = column(panel, 900);
    act(() => result.current.setShowing(true));
    rerender({ width: 900, scope: "agents" });
    expect(result.current.drawerOpen).toBe(false);
    rerender({ width: 900, scope: "ide" });
    expect(result.current.drawerOpen).toBe(false);
  });

  it("closes a column that is not remembered when the window leaves its docked range", () => {
    const { rerender, onOpenChange } = column(inspector, 1300);
    expect(onOpenChange).not.toHaveBeenCalled();
    rerender({ width: 1100, scope: "ide" });
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });
});
