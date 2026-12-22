/*
 * Core builds a project's debugger when the project opens (module-4-debug DESIGN §3.1): the bridge
 * counts only the opens that happened, and a change of the daemon's preference only once the daemon
 * took it. Independent review D4-2a (verification of the bridge contract).
 */
import { renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { bridge } from "./bridge";
import { useDiscoveryChanges, useProjectOpens } from "./debug-discovery";

const app = {
  OpenWorkspace: vi.fn(async (path: string) => ({ workspace: path, sessions: [], activeRuns: [] })),
  SetDaemonProgramDebugDiscovery: vi.fn(async (on: boolean) => ({ environment: false, discover: on, source: "", adapters: [], revision: "2" })),
};

function install() {
  (window as unknown as { go: unknown }).go = { main: { App: app } };
}

afterEach(() => {
  delete (window as unknown as { go?: unknown }).go;
});

describe("the bridge and the debugger setting", () => {
  it("counts every open, the same folder again too, and not a refused one", async () => {
    install();
    const { result } = renderHook(() => useProjectOpens());
    const before = result.current;
    await bridge.openWorkspace("/repo");
    await bridge.openWorkspace("/repo");
    app.OpenWorkspace.mockRejectedValueOnce(new Error("refused"));
    await expect(bridge.openWorkspace("/gone")).rejects.toThrow("refused");
    expect(result.current).toBe(before + 2);
  });

  it("counts a change only after the daemon took it", async () => {
    install();
    const { result } = renderHook(() => useDiscoveryChanges());
    const before = result.current;
    app.SetDaemonProgramDebugDiscovery.mockRejectedValueOnce(new Error("revision changed"));
    await expect(bridge.setDaemonProgramDebugDiscovery(true, "1")).rejects.toThrow("revision changed");
    expect(result.current).toBe(before);
    await expect(bridge.setDaemonProgramDebugDiscovery(true, "1")).resolves.toMatchObject({ discover: true, revision: "2" });
    expect(app.SetDaemonProgramDebugDiscovery).toHaveBeenLastCalledWith(true, "1");
    expect(result.current).toBe(before + 1);
  });
});
