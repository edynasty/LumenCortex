import { act, render, screen } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { PluginContribution, PluginDeclarativePage } from "../../types";
import { PluginContributions } from "./PluginContributions";

const mocks = vi.hoisted(() => ({ pluginDeclarativeCatalog: vi.fn(), pluginDeclarativeData: vi.fn(), pluginDeclarativeAction: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: mocks }));
const labels = copy.en;
const contribution: PluginContribution = {
  pluginId: "omp-import", pluginInstanceGeneration: "1", contributionId: "history",
  contributionApiVersion: 1, requiredContributionVersion: 1, renderer: "table", available: true,
  actions: [{ id: "read-entries", kind: "data" }, { id: "clear-entries", kind: "action" }],
};

function page(text: string, nextCursor?: string): PluginDeclarativePage {
  return { pluginInstanceGeneration: "1", rows: [{ status: text }], complete: !nextCursor, omitted: false, nextCursor };
}

async function openHistory(user: UserEvent) {
  render(<PluginContributions labels={labels} />);
  const selector = await screen.findByRole("combobox", { name: labels.pluginsContributions });
  await user.selectOptions(selector, screen.getByRole("option", { name: "omp-import · history" }));
  await user.click(screen.getByRole("button", { name: "read-entries" }));
  return selector;
}

describe("PluginContributions", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    mocks.pluginDeclarativeCatalog.mockResolvedValue({ contributions: [contribution, { ...contribution, contributionId: "changes" }] });
  });

  it.each(["cancel", "switch"] as const)("drops a late page on %s", async (reason) => {
    const user = userEvent.setup();
    const late = Promise.withResolvers<PluginDeclarativePage>();
    mocks.pluginDeclarativeData.mockResolvedValueOnce(page("Active", "page-2")).mockReturnValueOnce(late.promise);
    const selector = await openHistory(user);
    expect(await screen.findByRole("cell", { name: "Active" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: labels.pluginsContributionMore }));
    if (reason === "switch") {
      await user.selectOptions(selector, screen.getByRole("option", { name: "omp-import · changes" }));
    } else {
      await user.click(screen.getByRole("button", { name: labels.pluginsContributionCancel }));
      expect(screen.getByRole("button", { name: labels.pluginsContributionMore })).toBeEnabled();
    }
    await act(async () => late.resolve(page("Stale page")));
    expect(screen.queryByRole("cell", { name: "Stale page" })).not.toBeInTheDocument();
    if (reason === "cancel") expect(screen.getByRole("cell", { name: "Active" })).toBeInTheDocument();
  });

  it("renders plugin data as text and never resends an action with an unknown outcome", async () => {
    const user = userEvent.setup();
    const text = "<script>should never execute</script>";
    mocks.pluginDeclarativeData.mockResolvedValue(page(text));
    mocks.pluginDeclarativeAction.mockRejectedValue("OUTCOME_UNKNOWN");
    await openHistory(user);
    expect(await screen.findByRole("cell", { name: text })).toBeInTheDocument();
    expect(document.querySelector("script")).toBeNull();
    await user.click(screen.getByRole("button", { name: "clear-entries" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("OUTCOME_UNKNOWN");
    expect(mocks.pluginDeclarativeAction).toHaveBeenCalledTimes(1);
  });
});
