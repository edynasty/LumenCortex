import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThreadIntro } from "../components/thread/ThreadIntro";
import { ThreadOutcome } from "../components/thread/ThreadOutcome";
import { copy } from "../lib/i18n/app-copy";
import type { Session, TaskStateInfo } from "../types";
import { threadWorkspaceLabels } from "./presentation-model";
import { ThreadTasksLayer } from "./ThreadTasksLayer";

const mocks = vi.hoisted(() => ({
  taskState: vi.fn(),
  setTaskBrief: vi.fn(),
  editTaskReference: vi.fn(),
  editTaskNote: vi.fn(),
  resolveThread: vi.fn(),
  resetContext: vi.fn(),
  startProposedTask: vi.fn(),
  cancelSubtree: vi.fn(),
}));

vi.mock("../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

function session(status: string): Session {
  return {
    id: "s1",
    createdAt: "2026-11-27T00:00:00Z",
    updatedAt: "2026-11-27T00:00:00Z",
    status,
    goal: "Fix the window",
    final: "Updated the window.",
  };
}

const layer = (status: string, running = false) => (
  <ThreadTasksLayer
    session={session(status)}
    events={[]}
    subagents={[]}
    messages={[]}
    running={running}
    busy={false}
    labels={labels}
    onRefreshThread={async () => undefined}
    onOpenSession={() => undefined}
    onDelegationChange={() => undefined}
    delegationCeiling="propose"
  >
    {({ resolution, reviewLabel }) => (
      <>
        <ThreadIntro session={session(status)} resolution={resolution} />
        <ThreadOutcome session={session(status)} messages={[]} running={running} busy={false}
          settled={resolution?.tone === "done"} failureHeadline="" reviewLabel={reviewLabel}
          labels={threadWorkspaceLabels(labels)} onRetry={vi.fn()} />
      </>
    )}
  </ThreadTasksLayer>
);

describe("ThreadTasksLayer resolution", () => {
  beforeEach(() => {
    for (const mock of Object.values(mocks)) mock.mockReset();
  });

  const task = (state: string): TaskStateInfo => ({
    sessionId: "s1",
    version: 3,
    pendingEdits: 0,
    state: { brief: "Fix the window", resolution: { state }, windowStartSeq: 0 },
    obligations: [],
    readyForReview: true,
  });

  it("puts review readiness only in the completed answer's footer, never in the title or a follow-up", async () => {
    mocks.taskState.mockResolvedValue(task("open"));
    const { rerender } = render(layer("completed"));
    const hint = await screen.findByText(labels.taskReadyForReview);
    expect(hint.closest("footer")).not.toBeNull();
    expect(screen.getByRole("heading", { level: 1 }).closest("header")).not.toHaveTextContent(labels.taskReadyForReview);
    rerender(layer("completed", true));
    expect(screen.queryByText(labels.taskReadyForReview)).toBeNull();
    rerender(layer("interrupted"));
    expect(screen.queryByText(labels.taskReadyForReview)).toBeNull();
  });

  it.each([["done", labels.taskResolutionDone], ["dropped", labels.taskResolutionDropped]])("keeps the %s objective in the header", async (state, label) => {
    mocks.taskState.mockResolvedValue(task(state));
    render(layer("completed"));
    expect(await screen.findByText(label)).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 1 }).closest("header")).toHaveTextContent(label);
    expect(screen.queryByText(labels.taskReadyForReview)).toBeNull();
  });
});
