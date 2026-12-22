import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../lib/i18n/app-copy";
import type { Session, TaskStateInfo } from "../types";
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
  };
}

const layer = (status: string) => (
  <ThreadTasksLayer
    session={session(status)}
    events={[]}
    subagents={[]}
    messages={[]}
    running={false}
    busy={false}
    labels={labels}
    onRefreshThread={async () => undefined}
    onOpenSession={() => undefined}
    onDelegationChange={() => undefined}
    delegationCeiling="propose"
  >
    {({ resolution }) => <span data-testid="resolution">{resolution?.label ?? "none"}</span>}
  </ThreadTasksLayer>
);

describe("ThreadTasksLayer resolution", () => {
  beforeEach(() => {
    for (const mock of Object.values(mocks)) mock.mockReset();
  });

  // The conversation page's copy of the rule M2-L06 fixed in the Inspector's task pane: Core's
  // ReadyForReview holds vacuously before the first run, so a thread still in `created` says nothing,
  // and Core's word holds once it has run.
  it("says ready for review only once the thread has run", async () => {
    mocks.taskState.mockResolvedValue({
      sessionId: "s1",
      version: 3,
      pendingEdits: 0,
      state: { brief: "Fix the window", resolution: { state: "open" }, windowStartSeq: 0 },
      obligations: [],
      readyForReview: true,
    } satisfies TaskStateInfo);
    const { rerender } = render(layer("created"));
    expect(await screen.findByText(labels.taskResolutionOpen)).toBeTruthy();
    expect(screen.queryByText(labels.taskReadyForReview)).toBeNull();

    rerender(layer("completed"));
    expect(await screen.findByText(labels.taskReadyForReview)).toBeTruthy();
  });
});
