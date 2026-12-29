import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { AGENT_PANEL_WIDTH, CHANGES_WIDTH, INSPECTOR_WIDTH, PROJECTS_WIDTH, SIDEBAR_WIDTH, TERMINAL_HEIGHT, initialLayoutPreference, useLayoutPreference } from "./layout-preference";

describe("layout preference", () => {
  beforeEach(() => localStorage.clear());

  it("defaults to an expanded sidebar at the initial widths", () => {
    expect(initialLayoutPreference()).toEqual({
      sidebarCollapsed: false,
      sidebarWidth: PROJECTS_WIDTH.initial,
      inspectorWidth: INSPECTOR_WIDTH.initial,
      changesWidth: CHANGES_WIDTH.initial,
      terminalHeight: TERMINAL_HEIGHT.initial,
    });
    expect(initialLayoutPreference("ide").sidebarWidth).toBe(SIDEBAR_WIDTH.initial);
  });

  it("keeps a collapse choice saved under the pre-Lumen-Glass key", () => {
    localStorage.setItem("lcx-sidebar-collapsed", "1");
    expect(initialLayoutPreference().sidebarCollapsed).toBe(true);
  });

  it("clamps stored widths and ignores corrupt values", () => {
    localStorage.setItem("lcx-layout", JSON.stringify({ sidebarWidth: 9999, inspectorWidth: "wide", changesWidth: 100, terminalHeight: 20 }));
    expect(initialLayoutPreference()).toMatchObject({
      sidebarWidth: PROJECTS_WIDTH.max,
      inspectorWidth: INSPECTOR_WIDTH.initial,
      changesWidth: CHANGES_WIDTH.min,
      terminalHeight: TERMINAL_HEIGHT.min,
    });
    localStorage.setItem("lcx-layout", "{not json");
    expect(initialLayoutPreference().sidebarWidth).toBe(PROJECTS_WIDTH.initial);
  });

  it("persists changes and restores them on the next launch", () => {
    const { result } = renderHook(() => useLayoutPreference());
    act(() => result.current[1]({ sidebarCollapsed: true, sidebarWidth: 300, inspectorWidth: 360, changesWidth: 620, terminalHeight: 320 }));
    expect(initialLayoutPreference()).toEqual({ sidebarCollapsed: true, sidebarWidth: 300, inspectorWidth: 360, changesWidth: 620, terminalHeight: 320 });
    expect(localStorage.getItem("lcx-sidebar-collapsed")).toBeNull();
  });

  it("gives the IDE's Agent panel its own width range and drops the retired IDE layout", () => {
    // A panel wider than the Agents inspector may be is kept, and the v1 IDE layout (whose right
    // column was never chosen) does not narrow the panel to the inspector's default.
    localStorage.setItem("lcx-layout-ide", JSON.stringify({ inspectorWidth: INSPECTOR_WIDTH.initial }));
    expect(initialLayoutPreference("ide").inspectorWidth).toBe(AGENT_PANEL_WIDTH.initial);
    const { result } = renderHook(() => useLayoutPreference("ide"));
    act(() => result.current[1]({ ...result.current[0], inspectorWidth: 640 }));
    expect(initialLayoutPreference("ide").inspectorWidth).toBe(640);
    expect(initialLayoutPreference().inspectorWidth).toBe(INSPECTOR_WIDTH.initial);
    expect(localStorage.getItem("lcx-layout-ide")).toBeNull();
  });
});
