import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { DebugPane } from "./DebugPane";

const mocks = vi.hoisted(() => ({ host: vi.fn(), set: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { programDebugHost: mocks.host, setDaemonProgramDebugDiscovery: mocks.set } }));

const labels = copy.en;
const where = { globalPath: "", workspace: "/repo" };

beforeEach(() => {
  mocks.host.mockReset();
  mocks.set.mockReset();
});

describe("Settings → Debugging", () => {
  // DESIGN §3.1: Core builds the debugger when the project opens, so a switch the open project was not
  // opened with says it applies after a reopen and offers one.
  it("says a changed switch applies after the project reopens, and reopens it", async () => {
    mocks.host.mockResolvedValue({ environment: false, discover: true, source: "", adapters: [] });
    const reopen = vi.fn();
    render(<DebugPane locale="en" labels={labels} where={where} onReopenProject={reopen} onError={() => {}} />);
    expect(await screen.findByText(labels.rdReopenBody)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: labels.rdReopen }));
    expect(reopen).toHaveBeenCalled();
  });

  it("lists the open project's debuggers with Core's reason for the unavailable ones", async () => {
    mocks.host.mockResolvedValue({
      environment: false, discover: true, source: "setting",
      adapters: [{ id: "lldb", language: "c", available: true, version: "19" }, { id: "delve", language: "go", available: false, reason: "dlv not on PATH" }],
    });
    render(<DebugPane locale="en" labels={labels} where={where} onError={() => {}} />);
    expect(await screen.findByText("dlv not on PATH")).toBeInTheDocument();
    expect(screen.getByText(`${labels.settingsDebugAvailable} 19`)).toBeInTheDocument();
    expect(screen.queryByText(labels.rdReopenBody)).toBeNull();
  });

  it("changes the daemon's preference against the revision shown, and leaves it alone when LCX_DEBUG_CONFIG decides", async () => {
    mocks.host.mockResolvedValue({ environment: false, discover: false, source: "", adapters: [], revision: "7" });
    mocks.set.mockResolvedValue({ environment: false, discover: true, source: "", adapters: [], revision: "8" });
    const { unmount } = render(<DebugPane locale="en" labels={labels} where={where} onError={() => {}} />);
    const toggle = await screen.findByRole("switch", { name: labels.settingsDebugDiscover });
    await waitFor(() => expect(toggle).toBeEnabled());
    await userEvent.click(toggle);
    expect(mocks.set).toHaveBeenCalledWith(true, "7");
    await waitFor(() => expect(toggle).toHaveAttribute("aria-checked", "true"));
    unmount();

    mocks.host.mockResolvedValue({ environment: true, discover: false, source: "environment", adapters: [] });
    render(<DebugPane locale="en" labels={labels} where={where} onError={() => {}} />);
    expect(await screen.findByText(labels.settingsDebugEnvironment)).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: labels.settingsDebugDiscover })).toBeDisabled();
  });
});
