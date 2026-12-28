import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ComponentProps } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../lib/i18n/app-copy";
import type { ConfigState } from "../types";
import { SETTINGS_REF } from "../workbench/ide/resources";
import { initialState, reduce } from "../workbench/store/reducer";
import { setIdeSettingsSlot } from "./settings-host";
import { WorkspaceLayers } from "./WorkspaceLayers";
import type { WorkspaceRoute } from "./workspace-route";

const mocks = vi.hoisted(() => ({ saveConcurrency: vi.fn(), mcpConfigScopeView: vi.fn() }));
// The provider and general panes read more of the bridge than this test uses; they resolve to nothing here.
vi.mock("../lib/bridge", () => ({
  bridge: new Proxy(mocks, {
    get: (target, name) => (name in target ? target[name as keyof typeof target] : () => Promise.resolve(null)),
  }),
  onMenuCommand: () => () => undefined,
}));

const labels = copy.en;
const config: ConfigState = {
  workspace: "/repo",
  trusted: true,
  model: "",
  failover: [],
  models: [],
  warnings: [],
  globalPath: "/home/lumencortex.json",
  globalDigest: "sha256:g",
  concurrency: {
    current: { maxAgents: 16, maxChildrenPerParent: 8 },
    default: { maxAgents: 16, maxChildrenPerParent: 8 },
    max: { maxAgents: 64, maxChildrenPerParent: 32 },
  },
} as ConfigState;

// The shell's settings host: the element AppShell renders into the main pane.
function shellHost() {
  const host = document.createElement("div");
  host.id = "workbench-settings-host";
  document.body.append(host);
  return host;
}

type Props = ComponentProps<typeof WorkspaceLayers>;

function layers(overrides: Partial<Props>): Props {
  return {
    route: { kind: "settings", pane: "general" },
    workbenchState: initialState(),
    quickOpen: { open: false, recent: [], onOpen: vi.fn(), onClose: vi.fn() },
    projectSwitch: { open: false, runs: 0, proceed: vi.fn(), cancel: vi.fn() },
    settings: { open: false, pane: "general", mounted: false },
    paletteOpen: false,
    paletteActions: [],
    groups: [],
    error: "",
    labels,
    locale: "en",
    themePreference: "system",
    workspace: "/repo",
    config,
    trusting: false,
    plugins: { plugins: [], loading: false } as never,
    sessionId: "",
    runtime: {} as never,
    ompImport: { open: false, sourceId: "", setOpen: vi.fn(), openFor: vi.fn(), openSession: vi.fn() } as never,
    worktreeCleanupTarget: null,
    onSettingsChange: vi.fn(),
    onCloseSettings: vi.fn(),
    onOpenSettings: vi.fn(),
    onLocaleChange: vi.fn(),
    onThemePreferenceChange: vi.fn(),
    onTrust: vi.fn(),
    onConfigChanged: vi.fn(),
    onError: vi.fn(),
    onPaletteOpenChange: vi.fn(),
    onSetRoute: vi.fn(),
    onWorktreeCleanupTargetChange: vi.fn(),
    onWorktreeCleanupCompleted: vi.fn(),
    onClearError: vi.fn(),
    ...overrides,
  } as Props;
}

describe("the settings tab keeps unsaved edits while the project is open", () => {
  let host: HTMLElement;

  beforeEach(() => {
    mocks.saveConcurrency.mockReset();
    document.querySelectorAll("#workbench-settings-host").forEach((el) => el.remove());
    host = shellHost();
  });

  it("uses global MCP after the attachment closes even if there is no global model document", async () => {
    mocks.mcpConfigScopeView.mockResolvedValue({ scopeKind: "global", records: [], attachmentId: "" });
    render(<WorkspaceLayers {...layers({ route: { kind: "settings", pane: "mcp" },
      config: { ...config, workspace: "", globalDigest: "", trusted: false } })} />);
    expect(await within(host).findByRole("radio", { name: labels.mcpGlobalScope })).toBeChecked();
    expect(within(host).getByRole("radio", { name: labels.mcpProjectScope })).toBeDisabled();
    expect(mocks.mcpConfigScopeView.mock.calls).toEqual([["global"]]);
  });

  it("keeps a typed draft across tab switches and a close, and drops it when the project changes", async () => {
    const user = userEvent.setup();
    const { rerender } = render(<WorkspaceLayers {...layers({})} />);
    const page = await waitFor(() => within(host).getByRole("region", { name: labels.settings }));

    const field = within(page).getAllByRole("spinbutton")[0] as HTMLInputElement;
    await user.clear(field);
    await user.type(field, "9");
    expect(field.value).toBe("9");

    // The tab is no longer the route (another tab is active): the view stays mounted, hidden.
    rerender(<WorkspaceLayers {...layers({ route: { kind: "new-task" } })} />);
    expect(within(host).getByRole("region", { name: labels.settings })).toBeInTheDocument();

    // Closing the settings tab leaves the view mounted too; reopening it shows the same draft.
    rerender(<WorkspaceLayers {...layers({ route: { kind: "thread", sessionId: "s1" } })} />);
    rerender(<WorkspaceLayers {...layers({ route: { kind: "settings", pane: "general" } })} />);
    const reopened = within(host).getByRole("region", { name: labels.settings });
    expect((within(reopened).getAllByRole("spinbutton")[0] as HTMLInputElement).value).toBe("9");

    // A different project remounts the view, so the draft belongs to the previous project and is gone.
    rerender(<WorkspaceLayers {...layers({ workspace: "/other", config: { ...config, workspace: "/other" } as ConfigState, route: { kind: "settings", pane: "general" } as WorkspaceRoute })} />);
    const other = within(host).getByRole("region", { name: labels.settings });
    expect(within(other).getAllByRole("spinbutton")[0]).toHaveValue(config.concurrency.current.maxAgents);
  });

  it("moves the same view, draft included, into the IDE's settings editor and back", async () => {
    const user = userEvent.setup();
    const { rerender } = render(<WorkspaceLayers {...layers({})} />);
    const page = await waitFor(() => within(host).getByRole("region", { name: labels.settings }));
    const field = within(page).getAllByRole("spinbutton")[0] as HTMLInputElement;
    await user.clear(field);
    await user.type(field, "9");

    // The IDE in front with its settings editor active: the view moves into that editor, not a copy.
    const slot = document.createElement("div");
    document.body.append(slot);
    setIdeSettingsSlot(slot);
    try {
      const ide = reduce(reduce(initialState(), { type: "ideOpen", ref: SETTINGS_REF, position: { view: "general" } }), { type: "setMode", mode: "ide" });
      rerender(<WorkspaceLayers {...layers({ route: { kind: "new-task" }, workbenchState: ide })} />);
      expect(slot.contains(field)).toBe(true);
      expect(field.value).toBe("9");

      // Agents in front again: the same element is back in the tab's host.
      rerender(<WorkspaceLayers {...layers({ workbenchState: reduce(ide, { type: "setMode", mode: "agents" }) })} />);
      expect(host.contains(field)).toBe(true);
      expect(field.value).toBe("9");
    } finally {
      setIdeSettingsSlot(null);
      slot.remove();
    }
  });
});

describe("the welcome screen (no project) keeps Settings as a sheet", () => {
  it("app.settings mounts the sheet and creates no settings tab", async () => {
    const { useWorkspaceCommands } = await import("./useWorkspaceCommands");
    const { workbench } = await import("../workbench/store/store");
    const { useState } = await import("react");
    workbench.load("welcome-settings");

    function Harness() {
      const [settings, setSettings] = useState<import("./useWorkspaceCommands").SettingsState>({ open: false, pane: "general", mounted: false });
      const [route, setRoute] = useState<WorkspaceRoute>({ kind: "new-task" });
      const commands = useWorkspaceCommands({
        route,
        selectedSessionId: "",
        workbenchState: workbench.getState(),
        sessions: [],
        shell: { current: null } as never,
        workspace: "",
        locale: "en",
        labels: labels,
        settings,
        paletteOpen: false,
        onSetRoute: setRoute,
        onSettingsChange: setSettings,
        onPaletteOpenChange: vi.fn(),
        onNewTask: vi.fn(),
        onPickWorkspace: vi.fn(),
        onLocaleChange: vi.fn(),
        onThemePreferenceChange: vi.fn(),
        error: "",
        onClearError: vi.fn(),
        onOpenWorkspace: vi.fn(),
        onInspectorTabChange: vi.fn(),
        onInspectorOpenChange: vi.fn(),
      } as never);
      return (
        <>
          <button onClick={() => commands.run("app.settings")}>run-settings</button>
          <WorkspaceLayers {...layers({ route, settings, workspace: "", onSettingsChange: setSettings, onSetRoute: setRoute })} />
        </>
      );
    }

    render(<Harness />);
    await userEvent.click(screen.getByRole("button", { name: "run-settings" }));
    expect(await screen.findByRole("dialog", { name: labels.settings })).toBeVisible();
    expect(screen.queryByRole("region", { name: labels.settings })).toBeNull();
    expect(workbench.getState().agents.tabs.some((tab) => tab.ref.kind === "settings")).toBe(false);
  });
});
