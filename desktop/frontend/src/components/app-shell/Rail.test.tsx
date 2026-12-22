import type { ComponentProps } from "react";
import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { setPluginRailVisible } from "../../lib/rail-plugins";
import type { PluginInfo } from "../../types";
import { Rail } from "./Rail";

const labels = copy.en;

const ompPlugin: PluginInfo = {
  manifest: {
    id: "omp-import",
    name: "OMP session import",
    version: "1.0.0",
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

const quietPlugin: PluginInfo = {
  manifest: { id: "quiet", name: "Quiet plugin", version: "0.2.0", apiVersion: 1, capabilities: [] },
  builtin: false,
  enabled: true,
  state: "registered",
  failures: 0,
};

function renderRail(overrides: Partial<ComponentProps<typeof Rail>> = {}) {
  const props = {
    page: "threads" as const,
    settingsOpen: false,
    attention: 0,
    worktrees: 0,
    plugins: [ompPlugin],
    labels,
    onNavigate: vi.fn(),
    onOpenSettings: vi.fn(),
    onOpenImport: vi.fn(),
    ...overrides,
  };
  render(<Rail {...props} />);
  return props;
}

describe("Rail", () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it("offers the pages of work and Settings, and no configuration page", () => {
    renderRail({ plugins: [] });
    const rail = screen.getByRole("navigation", { name: labels.mainNav });
    expect(within(rail).getAllByRole("button").map((button) => button.getAttribute("aria-label"))).toEqual([
      labels.threadsPage, labels.allSessions, labels.contextPage, labels.sourceControl, labels.settings,
    ]);
  });

  it("pins an enabled plugin's primary entry and opens its source", async () => {
    const user = userEvent.setup();
    const props = renderRail({ plugins: [ompPlugin, quietPlugin] });

    const entry = screen.getByRole("button", { name: labels.pluginEntryImport });
    expect(entry).not.toHaveAttribute("title");
    // The bubble repeats the control's name, so it is hidden from assistive technology.
    expect(entry.parentElement!.querySelector(".desktop-tooltip-content")).toHaveAttribute("aria-hidden", "true");
    // The manifest's semantic icon name becomes the import glyph, not the generic puzzle.
    expect(entry.querySelector("svg")).toHaveClass("lucide-file-input");
    await user.click(entry);
    expect(props.onOpenImport).toHaveBeenCalledWith("omp");
  });

  it("drops a hidden or disabled plugin from the rail", () => {
    const { unmount } = render(<Rail
      page="threads" settingsOpen={false} attention={0} worktrees={0} plugins={[ompPlugin]} labels={labels}
      onNavigate={vi.fn()} onOpenSettings={vi.fn()} onOpenImport={vi.fn()}
    />);
    expect(screen.getByRole("button", { name: labels.pluginEntryImport })).toBeInTheDocument();
    act(() => setPluginRailVisible("omp-import", false));
    expect(screen.queryByRole("button", { name: labels.pluginEntryImport })).toBeNull();
    unmount();

    renderRail({ plugins: [{ ...ompPlugin, enabled: false, state: "disabled" }] });
    expect(screen.queryByRole("button", { name: labels.pluginEntryImport })).toBeNull();
  });
});
