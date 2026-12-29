import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy, type Locale } from "../../lib/i18n/app-copy";
import type { PluginCatalog, PluginInfo, PluginRuntimeStatus } from "../../types";
import { usePluginCatalog } from "../plugins/usePluginCatalog";
import { PluginsPane } from "./PluginsPane";

const mocks = vi.hoisted(() => ({
  plugins: vi.fn(),
  setPluginEnabled: vi.fn(),
  pluginDeclarativeCatalog: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

const ompPlugin: PluginInfo = {
  manifest: {
    id: "omp-import",
    name: "OMP session import",
    version: "1.0.0",
    description: "Reads oh-my-pi (OMP) JSONL sessions read-only and imports their visible history.",
    apiVersion: 1,
    capabilities: ["session-import"],
    icon: "import",
  },
  builtin: true,
  enabled: true,
  state: "running",
  failures: 0,
  importSource: { id: "omp", name: "OMP", converter: 1 },
};

function catalog(plugins: PluginInfo[], patch: Partial<PluginCatalog> = {}): PluginCatalog {
  return {
    apiVersion: 1,
    plugins,
    stateReadable: true,
    statePath: { kind: "global_plugins_file" },
    ...patch,
  };
}

type PaneProps = {
  onError: (message: string) => void;
  onOpenImport: (sourceId: string) => void;
  workspace?: string;
  generation?: number;
  locale?: Locale;
};

// The pane over the controller the workspace owns (WorkspaceView), reading Core through the bridge.
function Pane({ onError, onOpenImport, workspace = "/ws/a", generation = 1, locale = "en" }: PaneProps) {
  const controller = usePluginCatalog({ workspace, workspaceGeneration: generation, labels: copy[locale], onError });
  return <PluginsPane labels={copy[locale]} locale={locale} controller={controller} onOpenImport={onOpenImport} />;
}

function renderPane(props: Partial<PaneProps> = {}) {
  const onError = vi.fn();
  const onOpenImport = vi.fn();
  const view = render(<Pane onError={onError} onOpenImport={onOpenImport} {...props} />);
  const rerender = (next: Partial<PaneProps>) => view.rerender(<Pane onError={onError} onOpenImport={onOpenImport} {...props} {...next} />);
  return { onError, onOpenImport, rerender };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}

// No physical location, closed code or raw failure text may reach the page.
function expectNoLeak() {
  const text = document.body.textContent ?? "";
  for (const raw of ["PLUGIN_FAILURE_RECORDED", "PLUGIN_STATE_UNREADABLE", "global_plugins_file", "plugins.json", "undefined", "/home/"]) {
    expect(text).not.toContain(raw);
  }
}

const railSwitch = () => screen.getByRole("switch", { name: `${labels.pluginRailShow} OMP session import` });

const running: PluginRuntimeStatus = {
  pluginId: "omp-import", enabled: true, state: "running", pending: false,
  instanceGeneration: "1", leasedHandles: 0, failures: 0,
};

describe("PluginsPane", () => {
  beforeEach(() => {
    for (const fn of Object.values(mocks)) fn.mockReset();
    localStorage.clear();
    mocks.pluginDeclarativeCatalog.mockResolvedValue({ contributions: [] });
  });

  it.each([
    ["draining", { ...running, enabled: false, state: "draining", pending: true, leasedHandles: 2 }, labels.pluginsRuntimeDraining],
    ["faulted", { ...running, state: "failed", pending: true, failures: 1 }, labels.pluginsRuntimeFault],
    ["converged", running, labels.pluginsRuntimeConverged],
  ] as const)("reports a %s daemon runtime independently of the desired switch", async (_name, observed, label) => {
    mocks.plugins.mockResolvedValue(catalog([ompPlugin], {
      runtime: { observedGeneration: "1", plugins: [observed] },
    }));
    renderPane();
    expect(await screen.findByText(label)).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: ompPlugin.manifest.name })).toHaveAttribute("aria-checked", "true");
  });

  it("reports a daemon CAS conflict without retrying the toggle", async () => {
    const user = userEvent.setup();
    mocks.plugins.mockResolvedValue(catalog([ompPlugin], { runtime: { observedGeneration: "1", plugins: [running] } }));
    mocks.setPluginEnabled.mockRejectedValue("PRECONDITION_FAILED: plugins.json changed concurrently");
    renderPane();
    await user.click(await screen.findByRole("switch", { name: ompPlugin.manifest.name }));
    expect(await screen.findByRole("alert")).toHaveTextContent(labels.pluginsDesiredConflict);
    expect(mocks.setPluginEnabled).toHaveBeenCalledTimes(1);
  });

  it("lists a plugin with its identity, state and capabilities", async () => {
    mocks.plugins.mockResolvedValue(catalog([ompPlugin]));
    renderPane();

    expect(await screen.findByText("OMP session import")).toBeInTheDocument();
    expect(screen.getByText("omp-import · v1.0.0")).toBeInTheDocument();
    expect(screen.getByText("session-import")).toBeInTheDocument();
    expect(screen.getByText(labels.pluginsBuiltin)).toBeInTheDocument();
    expect(screen.getByText(labels.pluginsStateRunning)).toBeInTheDocument();
    expect(screen.getByText(`${labels.pluginsStatePath}: ${labels.pluginsStateLocationGlobal}`)).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "OMP session import" })).toHaveAttribute("aria-checked", "true");
    expect(screen.queryByRole("alert")).toBeNull();
    expectNoLeak();
  });

  it("names an unfamiliar location kind generically and omits an absent one", async () => {
    mocks.plugins.mockResolvedValueOnce(catalog([ompPlugin], { statePath: { kind: "future_store" } }));
    const { rerender } = renderPane();
    expect(await screen.findByText(`${labels.pluginsStatePath}: ${labels.pluginsStateLocationOther}`)).toBeInTheDocument();
    expect(document.body.textContent).not.toContain("future_store");

    mocks.plugins.mockResolvedValueOnce(catalog([ompPlugin], { statePath: undefined }));
    rerender({ generation: 2 });
    await screen.findByText("OMP session import");
    expect(screen.queryByText(new RegExp(labels.pluginsStatePath))).toBeNull();
  });

  it("runs the plugin's entry on its import source", async () => {
    const user = userEvent.setup();
    mocks.plugins.mockResolvedValue(catalog([ompPlugin]));
    const { onOpenImport } = renderPane();

    await user.click(await screen.findByRole("button", { name: labels.pluginEntryImport }));
    expect(onOpenImport).toHaveBeenCalledWith("omp");
  });

  it("disables a disabled plugin's entry and activity-bar switch, and says why", async () => {
    mocks.plugins.mockResolvedValue(catalog([{ ...ompPlugin, enabled: false, state: "disabled" }]));
    renderPane();

    expect(await screen.findByRole("button", { name: labels.pluginEntryImport })).toBeDisabled();
    expect(screen.getByText(labels.pluginEntryDisabled)).toBeInTheDocument();
    expect(railSwitch()).toBeDisabled();
  });

  it("writes the activity-bar preference and keeps the switch in step", async () => {
    const user = userEvent.setup();
    mocks.plugins.mockResolvedValue(catalog([ompPlugin]));
    renderPane();
    await screen.findByText("OMP session import");

    expect(railSwitch()).toHaveAttribute("aria-checked", "true");
    await user.click(railSwitch());
    expect(railSwitch()).toHaveAttribute("aria-checked", "false");
    expect(JSON.parse(localStorage.getItem("lcx-rail-plugins") ?? "[]")).toEqual(["omp-import"]);

    await user.click(railSwitch());
    expect(railSwitch()).toHaveAttribute("aria-checked", "true");
    expect(JSON.parse(localStorage.getItem("lcx-rail-plugins") ?? "[]")).toEqual([]);
  });

  it("shows a failed plugin's localized failure, count and when it last failed (NEON-W1-N02)", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date("2026-12-19T12:00:00Z"));
    try {
      mocks.plugins.mockResolvedValue(catalog([
        { ...ompPlugin, enabled: true, state: "failed", error: "PLUGIN_FAILURE_RECORDED", failures: 3, lastFailureAt: "2026-12-19T11:55:00Z" },
      ]));
      renderPane();

      expect(await screen.findByText(labels.pluginsStateFailed)).toBeInTheDocument();
      expect(screen.getByRole("alert")).toHaveTextContent(labels.pluginsFailureRecorded);
      const counts = screen.getByText(new RegExp(labels.pluginsFailures.replace("{count}", "3")));
      // The {time} slot is filled with the relative time: no placeholder is left in the text.
      expect(counts.textContent).toMatch(/Last failure: \S/);
      expect(counts.textContent).not.toMatch(/[{}]/);
      expect(counts.textContent).toContain("5");
      expectNoLeak();
    } finally {
      vi.useRealTimers();
    }
  });

  it("keeps a running plugin's recorded failure visible in Chinese", async () => {
    mocks.plugins.mockResolvedValue(catalog([
      { ...ompPlugin, state: "running", error: "PLUGIN_FAILURE_RECORDED", failures: 1, lastFailureAt: new Date(Date.now() - 60_000).toISOString() },
    ]));
    renderPane({ locale: "zh-CN" });

    const zh = copy["zh-CN"];
    expect(await screen.findByText(zh.pluginsStateRunning)).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent(zh.pluginsFailureRecorded);
    const counts = screen.getByText(new RegExp(zh.pluginsFailures.replace("{count}", "1")));
    expect(counts.textContent).not.toMatch(/[{}]/);
    expect(counts.textContent).toContain(zh.pluginsLastFailure.split("{time}")[0]);
    expectNoLeak();
  });

  it("labels a lifecycle state this Desktop does not know without a blank or undefined badge", async () => {
    mocks.plugins.mockResolvedValue(catalog([{ ...ompPlugin, state: "quarantined" }]));
    renderPane();

    const badge = await screen.findByText(labels.pluginsStateUnknown);
    expect(badge.className.trim()).toBe("setting-state");
    expect(document.body.textContent).not.toContain("quarantined");
    expectNoLeak();
  });

  it("disables the plugin through the bridge and re-reads the catalog", async () => {
    const user = userEvent.setup();
    mocks.plugins
      .mockResolvedValueOnce(catalog([ompPlugin]))
      .mockResolvedValueOnce(catalog([{ ...ompPlugin, enabled: false, state: "disabled" }]));
    mocks.setPluginEnabled.mockResolvedValue(undefined);
    renderPane();

    await user.click(await screen.findByRole("switch", { name: "OMP session import" }));

    expect(mocks.setPluginEnabled).toHaveBeenCalledWith("omp-import", false);
    await waitFor(() => expect(mocks.plugins).toHaveBeenCalledTimes(2));
    expect(await screen.findByText(labels.pluginsStateDisabled)).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "OMP session import" })).toHaveAttribute("aria-checked", "false");
  });

  it("shows a refused toggle inline and reports it", async () => {
    const user = userEvent.setup();
    mocks.plugins.mockResolvedValue(catalog([ompPlugin]));
    mocks.setPluginEnabled.mockRejectedValue("plugin state file is invalid: /home/.config/lumencortex/plugins.json");
    const { onError } = renderPane();

    await user.click(await screen.findByRole("switch", { name: "OMP session import" }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(labels.pluginsToggleError);
    expect(alert).toHaveTextContent("plugin state file is invalid");
    expect(onError).toHaveBeenCalledWith(expect.stringContaining("plugin state file is invalid"));
    expect(mocks.plugins).toHaveBeenCalledTimes(1);
  });

  it("explains an unreadable enablement state in either language, never by its code", async () => {
    mocks.plugins.mockResolvedValue(catalog([ompPlugin], { stateReadable: false, stateError: "PLUGIN_STATE_UNREADABLE" }));
    const { rerender } = renderPane();
    expect(await screen.findByRole("alert")).toHaveTextContent(labels.pluginsStateUnreadable);
    expectNoLeak();

    rerender({ locale: "zh-CN" });
    expect(await screen.findByRole("alert")).toHaveTextContent(copy["zh-CN"].pluginsStateUnreadable);
    expectNoLeak();
  });

  it("clears the previous project's catalog at once and drops its late answer", async () => {
    const late = deferred<PluginCatalog>();
    mocks.plugins.mockReturnValueOnce(late.promise).mockResolvedValueOnce(catalog([{ ...ompPlugin, manifest: { ...ompPlugin.manifest, name: "B plugin" } }]));
    const { rerender } = renderPane({ workspace: "/ws/a", generation: 1 });
    expect(screen.getByText(labels.pluginsLoading)).toBeInTheDocument();

    rerender({ workspace: "/ws/b", generation: 2 });
    expect(await screen.findByText("B plugin")).toBeInTheDocument();
    await act(async () => late.resolve(catalog([ompPlugin])));
    expect(screen.getByText("B plugin")).toBeInTheDocument();
    expect(screen.queryByText("OMP session import")).toBeNull();
  });

  it("shows loading, not the old rows, when the same root is reopened, and drops an overtaken read", async () => {
    mocks.plugins.mockResolvedValueOnce(catalog([ompPlugin]));
    const { rerender } = renderPane({ workspace: "/ws/a", generation: 1 });
    await screen.findByText("OMP session import");

    const slow = deferred<PluginCatalog>();
    mocks.plugins.mockReturnValueOnce(slow.promise);
    rerender({ workspace: "/ws/a", generation: 2 });
    expect(screen.getByText(labels.pluginsLoading)).toBeInTheDocument();
    expect(screen.queryByText("OMP session import")).toBeNull();

    rerender({ workspace: "", generation: 3 });
    await act(async () => slow.resolve(catalog([ompPlugin])));
    expect(screen.queryByText("OMP session import")).toBeNull();
    expect(screen.getByText(labels.pluginsLoading)).toBeInTheDocument();
  });

  it("does not read without an open workspace", () => {
    renderPane({ workspace: "" });
    expect(mocks.plugins).not.toHaveBeenCalled();
    expect(screen.getByText(labels.pluginsLoading)).toBeInTheDocument();
  });

  it("says so when no plugin is registered", async () => {
    mocks.plugins.mockResolvedValue(catalog([]));
    renderPane();

    expect(await screen.findByText(labels.pluginsEmpty)).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  // NEON-SUBWP3-N01: an empty catalog still says that enablement could not be read, and where it lives.
  it("keeps the unreadable-state alert and location on an empty catalog", async () => {
    mocks.plugins.mockResolvedValue(catalog([], { stateReadable: false, stateError: "PLUGIN_STATE_UNREADABLE" }));
    renderPane();

    expect(await screen.findByText(labels.pluginsEmpty)).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent(labels.pluginsStateUnreadable);
    expect(screen.getByText(`${labels.pluginsStatePath}: ${labels.pluginsStateLocationGlobal}`)).toBeInTheDocument();
    expectNoLeak();
  });
});

// NEON-SUBWP3-F01 / N02: a toggle started for one workspace never reaches into the next one.
describe("usePluginCatalog toggle across owners", () => {
  beforeEach(() => {
    for (const fn of Object.values(mocks)) fn.mockReset();
    localStorage.clear();
  });

  const pluginB: PluginInfo = { ...ompPlugin, manifest: { ...ompPlugin.manifest, id: "b-plugin", name: "Plugin B" } };

  async function toggleInFlight() {
    const write = deferred<void>();
    mocks.setPluginEnabled.mockReturnValueOnce(write.promise);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("switch", { name: "OMP session import" }));
    expect(mocks.setPluginEnabled).toHaveBeenCalledWith("omp-import", false);
    return write;
  }

  for (const [name, next] of [
    ["another project", { workspace: "/ws/b", generation: 2 }],
    ["the same root reopened", { workspace: "/ws/a", generation: 2 }],
  ] as const) {
    it(`does not re-read for A or stall ${name} when A's toggle finishes after the switch`, async () => {
      mocks.plugins.mockResolvedValueOnce(catalog([ompPlugin]));
      const { rerender } = renderPane({ workspace: "/ws/a", generation: 1 });
      const write = await toggleInFlight();

      const readB = deferred<PluginCatalog>();
      mocks.plugins.mockReturnValueOnce(readB.promise);
      rerender(next);
      expect(mocks.plugins).toHaveBeenCalledTimes(2);

      await act(async () => write.resolve());
      expect(mocks.plugins).toHaveBeenCalledTimes(2);

      await act(async () => readB.resolve(catalog([pluginB])));
      expect(await screen.findByText("Plugin B")).toBeInTheDocument();
      expect(screen.queryByText(labels.pluginsLoading)).toBeNull();
      expect(mocks.plugins).toHaveBeenCalledTimes(2);
    });
  }

  it("does not read without a workspace when A's toggle finishes after the window closed it", async () => {
    mocks.plugins.mockResolvedValueOnce(catalog([ompPlugin]));
    const { rerender, onError } = renderPane({ workspace: "/ws/a", generation: 1 });
    const write = await toggleInFlight();

    rerender({ workspace: "", generation: 2 });
    await act(async () => write.resolve());

    expect(mocks.plugins).toHaveBeenCalledTimes(1);
    expect(onError).not.toHaveBeenCalled();
    expect(screen.getByText(labels.pluginsLoading)).toBeInTheDocument();
  });

  // Every render's controller, so the frame right after a switch is observed, not only the settled one.
  function Probe({ workspace, generation, frames }: { workspace: string; generation: number; frames: Array<{ owner: string; busyId: string; toggleError: string }> }) {
    const controller = usePluginCatalog({ workspace, workspaceGeneration: generation, labels, onError: () => {} });
    frames.push({ owner: `${workspace}#${generation}`, busyId: controller.busyId, toggleError: controller.toggleError });
    return (
      <button type="button" onClick={() => void controller.toggle(ompPlugin)}>
        toggle
      </button>
    );
  }

  it("shows the next owner no busy plugin and no toggle error from its first render", async () => {
    const frames: Array<{ owner: string; busyId: string; toggleError: string }> = [];
    mocks.plugins.mockResolvedValue(catalog([ompPlugin]));
    const write = deferred<void>();
    mocks.setPluginEnabled.mockReturnValueOnce(write.promise).mockRejectedValueOnce("refused");
    const view = render(<Probe workspace="/ws/a" generation={1} frames={frames} />);
    const user = userEvent.setup();

    await user.click(screen.getByRole("button", { name: "toggle" }));
    expect(frames.at(-1)).toMatchObject({ owner: "/ws/a#1", busyId: "omp-import" });
    view.rerender(<Probe workspace="/ws/b" generation={2} frames={frames} />);
    expect(frames.filter((frame) => frame.owner === "/ws/b#2" && frame.busyId !== "")).toEqual([]);
    await act(async () => write.resolve());

    await user.click(screen.getByRole("button", { name: "toggle" }));
    await waitFor(() => expect(frames.at(-1)?.toggleError).toContain("refused"));
    view.rerender(<Probe workspace="/ws/c" generation={3} frames={frames} />);
    expect(frames.filter((frame) => frame.owner === "/ws/c#3" && (frame.toggleError !== "" || frame.busyId !== ""))).toEqual([]);
  });
});
