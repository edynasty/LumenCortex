import { act, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { PROJECT_CHECKOUT } from "../../workbench/store/types";

const bridge = vi.hoisted(() => ({ lspStatus: vi.fn() }));
const listeners = vi.hoisted(() => new Set<(event: { type: string }) => void>());
vi.mock("../../lib/bridge", () => ({
  bridge,
  onRuntimeEvent: (listener: (event: { type: string }) => void) => {
    listeners.add(listener);
    return () => listeners.delete(listener);
  },
}));

import { IdeStatusBar } from "./IdeStatusBar";

const labels = copy.en;

function bar(shown: boolean) {
  return (
    <IdeStatusBar
      shown={shown}
      checkout={{ place: { path: "/repo", name: "repo" }, checkout: PROJECT_CHECKOUT, tether: { followed: "", pinned: null }, error: "", sessionIds: [], sessionTitle: (id) => id, onPin: () => undefined }}
      activeGroupId="g1"
      onShowDebug={() => undefined}
      labels={labels}
    />
  );
}

describe("IdeStatusBar language servers", () => {
  beforeEach(() => {
    bridge.lspStatus.mockReset();
    listeners.clear();
  });

  // DTI-R-06: the raw text of a failed read can carry paths; the item names its class only.
  it("names a failed read by its class, never Core's raw text", async () => {
    bridge.lspStatus.mockRejectedValue(new Error("open /Users/demo/.lumencortex/lsp.sock: permission denied"));
    render(bar(true));
    const item = await screen.findByRole("button", { name: /LSP/ });
    expect(item.getAttribute("title")).toContain(labels.regionDenied);
    expect(item.getAttribute("title")).not.toContain("lsp.sock");
  });

  it("reads nothing while hidden, and on showing again only for an event it missed", async () => {
    bridge.lspStatus.mockResolvedValue([]);
    const { rerender } = render(bar(true));
    await act(async () => undefined);
    expect(bridge.lspStatus).toHaveBeenCalledTimes(1);
    await act(async () => rerender(bar(false)));
    await act(async () => rerender(bar(true)));
    expect(bridge.lspStatus).toHaveBeenCalledTimes(1);
    await act(async () => rerender(bar(false)));
    await act(async () => listeners.forEach((listener) => listener({ type: "lsp.ready" })));
    expect(bridge.lspStatus).toHaveBeenCalledTimes(1);
    await act(async () => rerender(bar(true)));
    expect(bridge.lspStatus).toHaveBeenCalledTimes(2);
  });
});
