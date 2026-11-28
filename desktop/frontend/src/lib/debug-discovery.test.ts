/*
 * Core builds a project's debugger when the project opens (module-4-debug DESIGN §3.1): the bridge
 * hands Go the app's discovery setting before every open — the same folder again too — and counts
 * only the opens that happened. Independent review D4-2a (verification of the bridge contract).
 */
import { afterEach, describe, expect, it, vi } from "vitest";
import { bridge } from "./bridge";
import { debugDiscovery, setDebugDiscovery } from "./debug-discovery";

const order: string[] = [];
const app = {
  SetProgramDebugDiscovery: vi.fn(async (on: boolean) => { order.push(`discover:${on}`); }),
  OpenWorkspace: vi.fn(async (path: string) => { order.push(`open:${path}`); return { workspace: path, sessions: [], activeRuns: [] }; }),
  PickWorkspace: vi.fn(async () => { order.push("pick"); return { workspace: "/picked", sessions: [], activeRuns: [] }; }),
};

function install() {
  (window as unknown as { go: unknown }).go = { main: { App: app } };
}

afterEach(() => {
  order.length = 0;
  localStorage.clear();
  delete (window as unknown as { go?: unknown }).go;
});

describe("the bridge and the debugger setting", () => {
  it("sends the setting before every open, including the same folder again and a pick", async () => {
    install();
    setDebugDiscovery(true);
    await bridge.openWorkspace("/repo");
    await bridge.openWorkspace("/repo");
    setDebugDiscovery(false);
    await bridge.pickWorkspace();
    expect(order).toEqual(["discover:true", "open:/repo", "discover:true", "open:/repo", "discover:false", "pick"]);
  });

  it("changes Go first and then this Mac's value, so a re-read of the host already sees it", async () => {
    install();
    app.SetProgramDebugDiscovery.mockRejectedValueOnce(new Error("no backend"));
    await expect(bridge.setProgramDebugDiscovery(true)).rejects.toThrow("no backend");
    expect(debugDiscovery()).toBe(false);
    await bridge.setProgramDebugDiscovery(true);
    expect(debugDiscovery()).toBe(true);
  });
});
