import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { bridge } from "../../lib/bridge";
import type { HubCommandOutcome, HubView } from "../../lib/hub-types";
import { deliveryFixture } from "../../visual/delivery-fixture";
import { QueenBee } from "./QueenBee";

const parent = "parent";
const page = <QueenBee workspace="/work" sessionId={parent} locale="zh-CN" />;
async function setup() {
  const fx = deliveryFixture();
  vi.spyOn(bridge, "state").mockResolvedValue({ workspace: "/work", workspaceGeneration: 12, sessions: [], activeRuns: [] });
  const access = vi.spyOn(bridge, "deliveryAccess").mockImplementation(fx.DeliveryAccess);
  const hub = vi.spyOn(bridge, "hubView").mockImplementation(fx.GetHubView);
  const state = vi.spyOn(bridge, "taskState").mockImplementation(fx.GetTaskState);
  const write = vi.spyOn(bridge, "respawnDriftedHubTask");
  vi.spyOn(window, "confirm").mockReturnValue(true);
  return { fx, access, hub, state, write, view: await fx.GetHubView(parent) };
}
afterEach(() => vi.restoreAllMocks());

it("only the local parent may reassign an exact, visible work unit at the stored task version", async () => {
  const { write, state, hub } = await setup();
  write.mockResolvedValue({ status: "accepted", target: "PRIVATE_WORKER" } as HubCommandOutcome);
  const { container } = render(page);
  fireEvent.click(await screen.findByRole("button", { name: "由父级重派" }));
  await screen.findByText("已提交重派。");
  expect(state).toHaveBeenCalledWith(parent);
  expect(hub).toHaveBeenCalledWith(parent);
  expect(write).toHaveBeenCalledWith(
    12,
    { commandNamespace: "attached", commandId: expect.any(String) },
    {
      parentSessionId: parent,
      taskId: "task",
      childSessionId: "child",
      workUnitId: "api",
      expectedContractRev: 1,
      expectedRevision: 5,
    }
  );
  expect(container.innerHTML).not.toContain("PRIVATE_WORKER");
});

it.each(["reviewer", "security-reviewer"])(
  "%s suppresses poisoned identities, timestamps, sibling ordering, details and actions",
  async (role) => {
    const { fx, view, hub, state, write } = await setup();
    const poison = "PRIVATE_DO_NOT_RENDER";
    const author = {
      ...view.tasks[0],
      id: poison,
      taskId: poison,
      workerId: poison,
      agent: poison,
      goal: poison,
      error: poison,
      verification: poison,
      author: poison,
    };
    const blind = { ...author, agent: role };
    const info = await fx.GetTaskState(parent);
    state.mockResolvedValue({
      ...info,
      evidenceError: poison,
      state: { tasks: [{ ...info.state.tasks[0], objective: poison, startedAt: poison }] },
    });
    const v = {
      ...view,
      generatedAt: poison,
      eventCursor: { state: poison },
      agents: [
        {
          role: "worker",
          agent: poison,
          sessionId: poison,
          startedAt: poison,
          model: poison,
          state: poison,
          live: false,
          boundary: { event: poison },
          revision: 4,
        },
      ],
    };
    hub
      .mockResolvedValueOnce({ ...v, tasks: [author, blind] } as HubView)
      .mockResolvedValue({ ...v, tasks: [blind, author, author] } as HubView);
    const first = render(page);
    await screen.findByText("盲审隔离中");
    const html = first.container.innerHTML;
    expect(html).not.toContain(poison);
    expect(html).not.toContain(role);
    expect(screen.queryByText("由父级重派")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "刷新" }));
    await waitFor(() => expect(hub).toHaveBeenCalledTimes(2));
    await screen.findByText("盲审隔离中");
    expect(first.container.innerHTML).toBe(html);
    expect(write).not.toHaveBeenCalled();
  }
);

it("rejects a child view, a stale join and withheld sources; never renders Host errors", async () => {
  const { hub, view, write } = await setup();
  hub
    .mockResolvedValueOnce({ ...view, root: "another" })
    .mockResolvedValueOnce({ ...view, tasks: [{ ...view.tasks[0], workerId: "replaced" }] })
    .mockResolvedValueOnce({ ...view, tasks: [{ ...view.tasks[0], withheld: true }] })
    .mockRejectedValue(new Error("PRIVATE_ACTOR"));
  const { container } = render(page);
  for (const msg of [/打开父会话/, /本地任务状态不可用/, /任务信息受限/, /本地任务状态不可用/]) {
    await screen.findByText(msg);
    expect(screen.queryByText("由父级重派")).toBeNull();
    expect(container.innerHTML).not.toContain("PRIVATE_ACTOR");
    if (hub.mock.calls.length < 4) fireEvent.click(screen.getByRole("button", { name: "刷新" }));
  }
  expect(write).not.toHaveBeenCalled();
});

it("keeps drift readable without granting execution", async () => {
  const { access, fx } = await setup();
  access.mockResolvedValue({ ...(await fx.DeliveryAccess()), respawn: false });
  render(page);
  await waitFor(() => expect(screen.getByText(/工作单元 api/)).toBeTruthy());
  expect(screen.queryByRole("button", { name: "由父级重派" })).toBeNull();
});
