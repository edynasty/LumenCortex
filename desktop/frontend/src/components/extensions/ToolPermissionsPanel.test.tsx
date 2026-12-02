import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { draftBarLabels } from "../settings/DraftBar";
import { draftStore } from "../settings/draft-store";
import { ToolPermissionsPanel } from "./ToolPermissionsPanel";

const mocks = vi.hoisted(() => ({
  toolPermissions: vi.fn(),
  saveToolPermissions: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({
  bridge: mocks,
}));

const labels = {
  title: "Tool permissions",
  description: "Control tools",
  builtIn: "Built-in",
  language: "Language",
  subagents: "Subagents",
  mcp: "MCP",
  other: "Other",
  enabled: "Enabled",
  disabled: "Disabled",
  draftBar: draftBarLabels(copy.en),
  effect: copy.en.effectNextRun,
  empty: "No tools",
  legacyChanged: "Legacy file changed",
};

describe("ToolPermissionsPanel", () => {
  beforeEach(() => {
    draftStore.reset();
    mocks.toolPermissions.mockReset();
    mocks.saveToolPermissions.mockReset();
    mocks.toolPermissions.mockResolvedValue({ disabled: [], revision: 0 });
    mocks.saveToolPermissions.mockImplementation(async (value) => value);
  });

  it("persists a disabled built-in tool through the typed bridge", async () => {
    const user = userEvent.setup();
    render(
      <ToolPermissionsPanel
        workspace="/repo"
        mcpTools={[]}
        labels={labels}
        onError={() => undefined}
      />
    );

    const bash = await screen.findByRole("switch", { name: /^bash$/i });
    expect(bash).toHaveAttribute("aria-checked", "true");

    await user.click(bash);
    expect(bash).toHaveAttribute("aria-checked", "false");

    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(mocks.saveToolPermissions).toHaveBeenCalledWith({
        disabled: ["bash"],
        revision: 0,
      });
    });
  });

  it("keeps previously disabled unknown tools visible for recovery", async () => {
    mocks.toolPermissions.mockResolvedValue({ disabled: ["mcp__old__removed"], revision: 1 });

    render(
      <ToolPermissionsPanel
        workspace="/repo"
        mcpTools={[]}
        labels={labels}
        onError={() => undefined}
      />
    );

    const unknown = await screen.findByRole("switch", { name: /mcp__old__removed/i });
    expect(unknown).toHaveAttribute("aria-checked", "false");
  });

  it("saves against the revision it read and rebases the kept draft after Core refuses", async () => {
    const user = userEvent.setup();
    const onError = vi.fn();
    mocks.toolPermissions
      .mockResolvedValueOnce({ disabled: [], revision: 3 })
      .mockResolvedValueOnce({ disabled: ["lsp_rename"], revision: 4 });
    mocks.saveToolPermissions
      .mockRejectedValueOnce(new Error("PRECONDITION_FAILED: policy changed"))
      .mockImplementationOnce(async (value) => value);
    render(<ToolPermissionsPanel workspace="/repo" mcpTools={[]} labels={labels} onError={onError} />);

    await user.click(await screen.findByRole("switch", { name: /^bash$/i }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onError).toHaveBeenCalledWith("Error: PRECONDITION_FAILED: policy changed"));
    expect(mocks.saveToolPermissions).toHaveBeenLastCalledWith({ disabled: ["bash"], revision: 3 });
    // The policy is read again; the draft (bash off) is kept over Core's newer policy.
    await waitFor(() => expect(mocks.toolPermissions).toHaveBeenCalledTimes(2));
    expect(screen.getByRole("switch", { name: /^bash$/i })).toHaveAttribute("aria-checked", "false");

    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(mocks.saveToolPermissions).toHaveBeenLastCalledWith({ disabled: ["bash"], revision: 4 })
    );
  });

  it("says why saving is refused while the retired Desktop file changed", async () => {
    mocks.toolPermissions.mockResolvedValue({ disabled: [], revision: 2, legacyChanged: true });
    render(<ToolPermissionsPanel workspace="/repo" mcpTools={[]} labels={labels} onError={() => undefined} />);
    expect(await screen.findByRole("alert")).toHaveTextContent("Legacy file changed");
  });
});
