import { render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { ExecutionResource } from "../../lib/context-evidence-types";
import { ResourceInspector } from "./ResourceInspector";

const mocks = vi.hoisted(() => ({
  executionResources: vi.fn(),
  processCensus: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

const resource: ExecutionResource = {
  kernel: { language: "python", runtimeId: "python", sessionId: "k1", state: "idle", generation: 1, alive: true, createdAt: "2026-11-11T00:00:00Z" },
  health: { sessionId: "k1", runtimeId: "python", state: "idle", generation: 1, workerAlive: true, checkedAt: "2026-11-11T00:00:00Z" },
  limits: { wallSeconds: 120, cpuSeconds: 120, memoryBytes: 2147483648, outputBytes: 1048576, artifactBytes: 67108864, diskBytes: 536870912, memoryEnforcement: "supervised", cpuEnforcement: "hard", diskEnforcement: "hard", notes: ["memory supervised every 200ms"] },
};

describe("ResourceInspector", () => {
  beforeEach(() => {
    for (const mock of Object.values(mocks)) mock.mockReset();
    mocks.executionResources.mockResolvedValue([resource]);
  });

  it("renders Core's supervised process census with each row's enforcement", async () => {
    mocks.processCensus.mockResolvedValue([{
      owner: { sessionId: "s1", component: "eval", objectId: "k1" }, pid: 4242, state: "running",
      startedAt: "2026-11-11T00:00:00Z", rssBytes: 33554432,
      memoryEnforcement: "supervised", cpuEnforcement: "hard", diskEnforcement: "hard",
      memoryLimitBytes: 2147483648, memoryPollMs: 200,
    }]);
    render(<ResourceInspector sessionId="s1" labels={labels} />);
    expect(await screen.findByText(/#4242 eval/)).toBeTruthy();
    const row = screen.getByText(/#4242 eval/).closest("li") as HTMLElement;
    expect(row.textContent).toContain("supervised");
    expect(row.textContent).toContain("200ms");
    expect(row.textContent).toContain("RSS 32.00 MiB");
  });

  it("shows an empty census honestly", async () => {
    mocks.processCensus.mockResolvedValue([]);
    render(<ResourceInspector sessionId="s1" labels={labels} />);
    await waitFor(() => expect(mocks.processCensus).toHaveBeenCalledWith("s1"));
    expect(await screen.findByText(labels.resourceProcessesEmpty)).toBeTruthy();
  });
});