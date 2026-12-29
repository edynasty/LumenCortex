import { createRef } from "react";
import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { copy } from "../lib/i18n/app-copy";
import type { ShellActions } from "../components/app-shell/AppShell";
import { initialState } from "../workbench/store/reducer";
import { workbench } from "../workbench/store/store";
import { useWorkspaceCommands } from "./useWorkspaceCommands";
import type { IdeController } from "./hooks/useIdeController";
import type { IdeDebug } from "../components/ide/debug/useIdeDebug";
import type { PanelDock } from "./hooks/usePanelDock";
import type { WorkspaceRoute } from "./workspace-route";

vi.mock("../lib/execution-capability", () => ({ useExecutionEnabled: () => false }));

const t = copy.en;

afterEach(() => workbench.load(""));

function setup(route: WorkspaceRoute, error: string) {
  const ide = { showView: vi.fn(), openQuickOpen: vi.fn(), quickOpen: { open: false, recent: [], onOpen: vi.fn(), onClose: vi.fn() } };
  const debug = { start: vi.fn(() => true), askStop: vi.fn(() => true), step: vi.fn(() => true), toggleBreakpointAt: vi.fn() };
  const panel = { toggleTerminal: vi.fn(), toggleConsole: vi.fn() };
  const onSetRoute = vi.fn();
  const onInspectorTabChange = vi.fn();
  const onAuxiliaryChange = vi.fn();
  const shell = createRef<ShellActions | null>() as { current: ShellActions | null };
  shell.current = null;
  const { result } = renderHook(() => useWorkspaceCommands({
    route,
    selectedSessionId: "s1",
    ide: ide as unknown as IdeController,
    debug: debug as unknown as IdeDebug,
    panel: panel as unknown as PanelDock,
    workbenchState: initialState(),
    sessions: [],
    shell,
    workspace: "/repo",
    locale: "en",
    labels: t,
    settings: { open: false, pane: "general", mounted: false },
    paletteOpen: false,
    onSetRoute,
    onSettingsChange: vi.fn(),
    onPaletteOpenChange: vi.fn(),
    onNewTask: vi.fn(),
    onNewPanelConversation: vi.fn(),
    onAskAgent: vi.fn(),
    onFocusComposer: vi.fn(),
    onPickModel: vi.fn(),
    onPickWorkspace: vi.fn(),
    onLocaleChange: vi.fn(),
    onThemePreferenceChange: vi.fn(),
    error,
    onClearError: vi.fn(),
    onOpenWorkspace: vi.fn(),
    auxiliary: { view: "inspector", open: false },
    onAuxiliaryChange,
    onInspectorTabChange,
  }));
  return { result, onSetRoute, onInspectorTabChange, onAuxiliaryChange };
}

describe("recovery from a permissions error", () => {
  const permissions = "Error: tool is disabled by policy";

  it("opens the run tab where the conversation is in front", () => {
    const { result, onSetRoute, onInspectorTabChange, onAuxiliaryChange } = setup({ kind: "thread", sessionId: "s1" }, permissions);
    act(() => result.current.recovery?.run());
    expect(onSetRoute).not.toHaveBeenCalled();
    expect(onInspectorTabChange).toHaveBeenCalledWith("run");
    expect(onAuxiliaryChange).toHaveBeenCalledWith({ view: "inspector", open: true });
  });

  // The tab's position is the Notebook and Core's execution runtimes are off, so the conversation is
  // what is in front (DESIGN §15.1). The position must survive: it comes back when execution is on.
  it("brings the notebook-positioned tab's conversation forward without rewriting the position", () => {
    const { result, onSetRoute, onInspectorTabChange, onAuxiliaryChange } = setup({ kind: "thread", sessionId: "s1", view: "notebook" }, permissions);
    act(() => result.current.recovery?.run());
    expect(onSetRoute).not.toHaveBeenCalled();
    expect(onInspectorTabChange).toHaveBeenCalledWith("run");
    expect(onAuxiliaryChange).toHaveBeenCalledWith({ view: "inspector", open: true });
  });
});
