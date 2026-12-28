import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { DaemonManagedWorkspace, DaemonStatus } from "../../lib/daemon-types";
import { DaemonSection, useSettingsNotice } from "./DaemonSection";
import type { ConfigState } from "../../types";

const mocks = vi.hoisted(() => ({ status: vi.fn(), drain: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { daemonStatus: mocks.status, drainDaemon: mocks.drain } }));

const labels = copy.en;

function workspace(runs: string[]): DaemonManagedWorkspace {
  return {
    workspace: { workspaceId: "ws-1", path: "/repo", displayName: "repo", trusted: true },
    state: "open", attachments: 1,
    inventory: { activeRunSessions: runs, activeJobs: 0, admittingJobs: 0, lspServers: 0, mcpServers: 0, runningPlugins: 0, activeDebugSessions: 0 },
  };
}

function daemon(state: string, runs: string[] = []): DaemonStatus {
  return {
    mode: "daemon",
    connected: true,
    health: { serverInstanceId: "dmn_1", hostApi: "1.6", wireProtocol: "1.0", productVersion: "dev", state, startedAt: "", workspaceCount: 1, degradedCount: 0, activeStreams: 0, configGeneration: 1 },
    workspaces: [workspace(runs)],
  };
}

beforeEach(() => {
  mocks.status.mockReset();
  mocks.drain.mockReset();
});

describe("Settings → About → background service", () => {
  it("offers an idle-only retry, never confirms a busy stop, and refreshes after replacement", async () => {
    const user = userEvent.setup();
    mocks.status.mockResolvedValue({ ...daemon("ready", ["s-1"]), restartRequired: true, restartBlocked: "busy" });
    mocks.drain.mockResolvedValueOnce({ state: "ready", unconfirmed: true }).mockResolvedValueOnce({ state: "ready" });
    const onConfigChanged = vi.fn();
    const onDaemonRestarted = vi.fn();
    const config = { globalPath: "/home/lumencortex.yaml", globalDigest: "" } as ConfigState;
    function Notice() {
      return useSettingsNotice({ labels, config, workspace: "/repo", error: "", settingsVisible: false,
        onConfigChanged, onDaemonRestarted, onClearError: vi.fn() });
    }
    render(<Notice />);
    const button = await screen.findByRole("button", { name: labels.daemonRestart });
    await user.click(button);
    expect(await screen.findByText(labels.daemonStillBusy)).toBeVisible();
    expect(onConfigChanged).not.toHaveBeenCalled();
    await user.click(button);
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
    expect(mocks.drain.mock.calls.map(([action, confirm]) => [action, confirm])).toEqual([["restart", false], ["restart", false]]);
    expect(onDaemonRestarted).toHaveBeenCalledTimes(1);
    expect(onConfigChanged).toHaveBeenCalledTimes(1);
  });

  it("says the embedded window has no daemon and offers no drain", async () => {
    mocks.status.mockResolvedValue({ mode: "embedded", connected: false, workspaces: [] });
    render(<DaemonSection labels={labels} />);
    expect(await screen.findByText(labels.daemonEmbedded)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: labels.daemonStop })).toBeNull();
  });

  it("shows a failed workspace release and nothing once the next release succeeded", async () => {
    mocks.status.mockResolvedValueOnce({ ...daemon("ready"), lastReleaseError: "UNAVAILABLE: the daemon connection closed" });
    const { unmount } = render(<DaemonSection labels={labels} />);
    expect(await screen.findByTestId("daemon-release-failed")).toHaveTextContent("UNAVAILABLE: the daemon connection closed");
    unmount();
    mocks.status.mockResolvedValueOnce(daemon("ready"));
    render(<DaemonSection labels={labels} />);
    await screen.findByRole("button", { name: labels.daemonStop });
    expect(screen.queryByTestId("daemon-release-failed")).toBeNull();
  });

  it("asks for a second, explicit confirmation when a stop is refused with active work", async () => {
    mocks.status.mockResolvedValue(daemon("ready", ["s-1"]));
    mocks.drain.mockResolvedValueOnce({ state: "ready", unconfirmed: true, workspaces: [workspace(["s-1"])] });
    render(<DaemonSection labels={labels} />);
    await userEvent.click(await screen.findByRole("button", { name: labels.daemonStop }));
    expect(mocks.drain).toHaveBeenCalledTimes(1);
    expect(mocks.drain.mock.calls[0].slice(0, 2)).toEqual(["stop", false]);
    expect(await screen.findByTestId("daemon-unconfirmed")).toHaveTextContent("1 projects still have active work");
    // Nothing is re-sent on its own: only the user's second click confirms, under a new command id.
    expect(mocks.drain).toHaveBeenCalledTimes(1);
    mocks.drain.mockResolvedValueOnce({ state: "stopping", workspaces: [] });
    await userEvent.click(screen.getByRole("button", { name: labels.daemonStopConfirm }));
    await waitFor(() => expect(mocks.drain).toHaveBeenCalledTimes(2));
    const [first, second] = mocks.drain.mock.calls;
    expect(second.slice(0, 2)).toEqual(["stop", true]);
    expect(second[2]).not.toBe(first[2]);
  });

  it("never offers a drain without a live connection", async () => {
    mocks.status.mockResolvedValue({ mode: "daemon", connected: false, workspaces: [] });
    render(<DaemonSection labels={labels} />);
    expect(await screen.findByTestId("daemon-disconnected")).toHaveTextContent(labels.daemonNotConnected);
    expect(screen.getByRole("button", { name: labels.daemonStop })).toBeDisabled();
    expect(screen.getByRole("button", { name: labels.daemonQuiesce })).toBeDisabled();
  });

  it("offers resume while quiescing and shows an unknown state verbatim", async () => {
    mocks.status.mockResolvedValue(daemon("quiescing"));
    const { unmount } = render(<DaemonSection labels={labels} />);
    expect(await screen.findByRole("button", { name: labels.daemonResume })).toBeInTheDocument();
    unmount();
    mocks.status.mockResolvedValue(daemon("hibernating"));
    render(<DaemonSection labels={labels} />);
    expect(await screen.findByText("Unknown state (hibernating)")).toBeInTheDocument();
  });

  it("shows a drain refusal and does not retry it", async () => {
    mocks.status.mockResolvedValue(daemon("ready"));
    mocks.drain.mockRejectedValue("PERMISSION_DENIED: daemon.admin.v1");
    render(<DaemonSection labels={labels} />);
    await userEvent.click(await screen.findByRole("button", { name: labels.daemonQuiesce }));
    expect(await screen.findByRole("alert")).toHaveTextContent(labels.hostErrors.PERMISSION_DENIED);
    expect(mocks.drain).toHaveBeenCalledTimes(1);
  });
});
