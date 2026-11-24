import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { copy } from "../lib/i18n/app-copy";
import { initialState } from "../workbench/store/reducer";
import { workbench } from "../workbench/store/store";
import { useWorkspaceCommands } from "./useWorkspaceCommands";

const t = copy.en;

const retired =
  'Error: invalid configuration: /home/lumencortex.json: subagentModel is retired: set "agents": {"explore": {"models": [{"model": "<ref>"}]}, "worker": {"models": [{"model": "<ref>"}]}} instead';

afterEach(() => {
  workbench.load("");
});

function setup(error: string, workbenchState = initialState()) {
  const onSetRoute = vi.fn();
  const onMigrateSubagentModel = vi.fn();
  const onOpenWorkspace = vi.fn();
  const onPickWorkspace = vi.fn();
  const onClearError = vi.fn();
  const { result } = renderHook(() => useWorkspaceCommands({
    route: { kind: "new-task" },
    selectedSessionId: "",
    workbenchState,
    workspace: "/repo",
    locale: "en",
    labels: t,
    settings: { open: false, pane: "general", mounted: false },
    paletteOpen: false,
    onSetRoute,
    onSettingsChange: vi.fn(),
    onPaletteOpenChange: vi.fn(),
    onNewTask: vi.fn(),
    onPickWorkspace,
    onLocaleChange: vi.fn(),
    onThemePreferenceChange: vi.fn(),
    error,
    onClearError,
    onOpenWorkspace,
    onMigrateSubagentModel,
    onInspectorTabChange: vi.fn(),
    onInspectorOpenChange: vi.fn(),
  }));
  return { result, onSetRoute, onMigrateSubagentModel, onOpenWorkspace, onPickWorkspace, onClearError };
}

describe("the subagentModel migration prompt", () => {
  it("offers the one-click migration and calls the bridge repair", () => {
    const { result, onMigrateSubagentModel, onOpenWorkspace, onClearError } = setup(retired);
    expect(result.current.recovery?.label).toBe(t.subagentModelMigrate);
    result.current.recovery?.run();
    expect(onClearError).toHaveBeenCalledTimes(1);
    expect(onMigrateSubagentModel).toHaveBeenCalledTimes(1);
    // Migrating is not a workspace reopen.
    expect(onOpenWorkspace).not.toHaveBeenCalled();
  });

  it("offers no migrate action for any other configuration error", () => {
    const { result } = setup("Error: invalid configuration: /home/lumencortex.json: model \"a/b\" is not defined");
    expect(result.current.recovery?.label).toBe(t.providerConfig);
  });
});

describe("rail navigation", () => {
  it("focuses the most recently used tab that shows the page", () => {
    workbench.load("commands-test");
    workbench.dispatch({ type: "open", ref: { kind: "page", key: "context" } });
    workbench.dispatch({ type: "open", ref: { kind: "session", key: "s1" } });
    workbench.dispatch({ type: "open", ref: { kind: "page", key: "context" } });
    workbench.dispatch({ type: "open", ref: { kind: "session", key: "s2" } });
    const contextId = workbench.getState().tabs.find((tab) => tab.ref.key === "context")!.id;
    const { result, onSetRoute } = setup("", workbench.getState());
    // Session tabs are more recent in mru, but they do not show the context page, so the context tab wins.
    act(() => result.current.navigate("context"));
    expect(workbench.getState().activeTabId).toBe(contextId);
    expect(onSetRoute).not.toHaveBeenCalled();
  });

  it("opens the page's default route when no tab shows it", () => {
    workbench.load("commands-test");
    const { result, onSetRoute } = setup("", workbench.getState());
    act(() => result.current.navigate("scm"));
    expect(onSetRoute).toHaveBeenCalledWith({ kind: "scm", checkout: "main" });
    act(() => result.current.navigate("agents"));
    expect(onSetRoute).toHaveBeenLastCalledWith({ kind: "agents" });
  });
});

describe("the rail's Plugins page", () => {
  it("offers it in the palette on ⌘5 and navigates to it", () => {
    const { result, onSetRoute } = setup("");
    const action = result.current.paletteActions.find((item) => item.id === "page-plugins");
    expect(action?.keys).toBe("⌘5");
    expect(action?.label).toBe(t.pluginsPage);
    action?.run();
    expect(onSetRoute).toHaveBeenCalledWith({ kind: "plugins" });
  });

  it("handles ⌘5 in the global keydown handler", () => {
    const { onSetRoute } = setup("");
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "5", metaKey: true }));
    });
    expect(onSetRoute).toHaveBeenCalledWith({ kind: "plugins" });
  });
});
