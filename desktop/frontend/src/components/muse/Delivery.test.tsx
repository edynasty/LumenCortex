import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { bridge } from "../../lib/bridge";
import type { MuseAccess, MuseRequest, MuseResponse } from "../../lib/muse-types";
import type { WorktreesVerifyApplyView } from "../../types";
import { deliveryFixture } from "../../visual/delivery-fixture";
import { MuseView } from "./MuseView";
import { museCopy as t } from "./copy";
import { d, deliveryState } from "./delivery-copy";

const base = "a".repeat(40),
  dest = "c".repeat(40),
  digest = "sha256:" + "3".repeat(64);
const ref = { commandNamespace: "attached", commandId: expect.any(String) };
const identity = { botId: "muse", goalId: "release-check" };
const fixture = deliveryFixture();
const click = async (name: string | RegExp) => {
  const button = await screen.findByRole("button", { name });
  await waitFor(() => expect(button.hasAttribute("disabled")).toBe(false));
  fireEvent.click(button);
};
const fill = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
async function ledger() {
  await click(d.title);
  await click(/release-check/);
  await screen.findByText("refs/heads/main");
}
function mount(
  options: {
    access?: Partial<MuseAccess>;
    pending?: WorktreesVerifyApplyView;
    handle?: (q: MuseRequest) => MuseResponse | undefined;
  } = {}
) {
  const access = vi
    .spyOn(bridge, "museAccess")
    .mockResolvedValue({ version: "1.25", generation: "preview", namespace: "global", missing: {}, ...options.access });
  const call = vi.spyOn(bridge, "museCall").mockImplementation(async (q) => options.handle?.(q) ?? fixture.MuseCall(q));
  vi.spyOn(bridge, "deliveryAccess").mockImplementation(fixture.DeliveryAccess);
  const read = vi.spyOn(bridge, "pendingWorktreeApply").mockResolvedValue(options.pending ?? null);
  const apply = vi.spyOn(bridge, "verifyAndApplySessionWorktree");
  const resolve = vi.spyOn(bridge, "resolveWorktreeApply");
  vi.spyOn(bridge, "dispatchHolds").mockImplementation(fixture.DispatchHolds);
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  const history = vi.spyOn(bridge, "gitHistory").mockResolvedValue({
    branches: [{ name: "main", hash: base, current: true, remote: false }],
    commits: [{ hash: base, parents: [], author: "", timestamp: 0, subject: "" }],
    truncated: false,
  });
  const ui = render(<MuseView workspace="/repo" workspaceGeneration={8} />);
  return { access, call, read, apply, resolve, confirm, history, ui };
}
afterEach(() => {
  vi.restoreAllMocks();
  sessionStorage.clear();
});

it("creates a delivery draft with pinned guard material; zero acceptance is explicit", async () => {
  const { call } = mount({ handle: (q) => (q.operation === "GoalCreateDelivery" ? { data: identity } : undefined) });
  await click(d.title);
  await click(d.create);
  await screen.findByText(d.noBusiness);
  fill(t.objective, "verify API");
  fill(d.expectedBranch, "refs/heads/main");
  fill(d.base, base);
  fill(d.checkId, "unit");
  fill(d.checkDigest, digest);
  await click(t.createGoal);
  await waitFor(() =>
    expect(call).toHaveBeenCalledWith(
      expect.objectContaining({
        operation: "GoalCreateDelivery",
        commandId: expect.any(String),
        body: expect.objectContaining({
          botId: identity.botId,
          bindingId: "backend",
          objective: "verify API",
          acceptance: expect.objectContaining({
            baseOid: base,
            targetBranch: "refs/heads/main",
            guardChecks: [expect.objectContaining({ id: "unit", approvalEpoch: 1, specDigest: digest })],
            acceptanceChecks: [],
          }),
        }),
      })
    )
  );
  expect(call.mock.calls.some(([q]) => q.operation === "GoalAuthorize")).toBe(false);
});

it("publishes from the selected proof without reading, applying or requiring a clean checkout", async () => {
  const { call, history, apply } = mount({
    handle: (q) => (q.operation === "DispatchMerge" ? { data: { state: "queued" } } : undefined),
  });
  await ledger();
  await screen.findByText(d.reserved);
  await screen.findByText(d.syncing);
  await click(d.publish);
  expect(call).toHaveBeenCalledWith(
    expect.objectContaining({
      operation: "DispatchMerge",
      body: expect.objectContaining({
        ...identity,
        dispatchId: "dispatch-review",
        expectedRevision: 9,
        expectedOldOid: base,
        sourceCommit: "b".repeat(40),
        targetRef: "refs/lcx/delivery/release-check",
      }),
    })
  );
  await screen.findByText(t.committed);
  expect(history).not.toHaveBeenCalled();
  expect(apply).not.toHaveBeenCalled();
});

it("rejects a foreign proof before publication; permits emergency rejection at fence zero", async () => {
  const { call } = mount({
    handle: (q) =>
      q.operation === "DispatchEvidenceV2"
        ? { data: { dispatchId: "dispatch-review", orderDigest: "old" } }
        : q.operation === "DispatchCancelMerge"
          ? { data: { state: "cancelled" } }
          : undefined,
  });
  await ledger();
  await screen.findByText(d.specWarning);
  expect(screen.getByRole("button", { name: d.publish }).hasAttribute("disabled")).toBe(true);
  await click(d.refuse);
  await screen.findByText(t.committed);
  expect(call).toHaveBeenCalledWith(
    expect.objectContaining({
      operation: "DispatchCancelMerge",
      body: expect.objectContaining({ expectedRevision: 9, expectedFence: 0 }),
    })
  );
});

it("pages through publications and rechecks the branch even at the same HEAD before explicit confirmation", async () => {
  const { apply, history, confirm, read } = mount();
  await ledger();
  await click(t.next);
  await screen.findByText(d.notApplied);
  await waitFor(() => expect(history).toHaveBeenCalled());
  history.mockResolvedValueOnce({
    branches: [{ name: "other", current: true, remote: false, hash: base }],
    commits: [],
    truncated: false,
  });
  await click("重新核对并应用");
  await screen.findByText(/当前分支或 HEAD/);
  expect(confirm).not.toHaveBeenCalled();
  confirm.mockReturnValueOnce(false);
  await click("重新核对并应用");
  await waitFor(() => expect(confirm).toHaveBeenCalledWith(expect.stringContaining(dest)));
  expect(apply).not.toHaveBeenCalled();
  apply.mockResolvedValue({ state: "applied", deliveryOid: dest, proofDigest: digest });
  await click("重新核对并应用");
  await waitFor(() =>
    expect(apply).toHaveBeenCalledWith(8, ref, {
      goalId: identity.goalId,
      deliveryOid: dest,
      targetBranch: "refs/heads/main",
      expectedHead: base,
    })
  );
  await screen.findByText(new RegExp(`${d.applied} ·`));
  expect(read).toHaveBeenCalledWith(8);
});

it.each(["partial", "outcome_unknown"] as const)(
  "%s permits manual reconciliation only, retaining the old receipt namespace",
  async (state) => {
    const pending = { namespace: "retired", commandId: "original", deliveryOid: dest, state, proofDigest: digest };
    const { read, apply, resolve } = mount({ pending });
    await ledger();
    await click(t.next);
    await screen.findByText(/处理未决回执/);
    expect(screen.queryByText("重新核对并应用")).toBeNull();
    read.mockResolvedValue(null);
    resolve.mockResolvedValue({ ...pending, state: "resolved" });
    await click("记录人工核对");
    await screen.findByText(/已核销 ·/);
    expect(apply).not.toHaveBeenCalled();
    expect(resolve).toHaveBeenCalledWith(8, ref, {
      namespace: "retired",
      commandId: "original",
      proofDigest: digest,
      expectedState: state,
    });
  }
);

it("losing the apply response cannot trigger a second write, including when the first read found no pending proof", async () => {
  const { apply } = mount();
  apply.mockRejectedValue(new Error("private error"));
  await ledger();
  await click(t.next);
  await click("重新核对并应用");
  await screen.findByText(/未确认命令结果/);
  expect(screen.queryByText("重新核对并应用")).toBeNull();
  expect(apply).toHaveBeenCalledTimes(1);
});

it("releases an orphan from the attached Target without global grants, only after all independent attestations", async () => {
  const unlock = vi
    .spyOn(bridge, "resolveDispatchHold")
    .mockResolvedValue({ home: "detached-home", dispatchId: "orphan", proofDigest: digest, fence: 10, state: "resolved" });
  const { call } = mount({ access: { missing: { BotList: ["inspect"] } } });
  await click("派活隔离");
  await screen.findByText("orphan");
  for (const label of ["进程树已停止", "检出已清理"]) fireEvent.click(screen.getByLabelText(label));
  expect(screen.getByRole("button", { name: "核销隔离" }).hasAttribute("disabled")).toBe(true);
  fireEvent.click(screen.getByLabelText("外部会话已关闭"));
  await click("核销隔离");
  await screen.findByText("已核销 · orphan");
  expect(unlock).toHaveBeenCalledWith(8, ref, {
    home: "detached-home",
    dispatchId: "orphan",
    incarnation: "target-1",
    checkoutId: "isolated",
    expectedFence: 9,
    digest,
    processTreeStopped: true,
    checkoutClean: true,
    externalSessionClosed: true,
  });
  expect(call).not.toHaveBeenCalled();
});

it("binds every batch member to the exact approved work order, digest and revision", async () => {
  const { call } = mount({
    handle: (q) =>
      q.operation === "DispatchStartBatch"
        ? {
            data: {
              batchId: "two",
              slots: [
                { slotNo: 1, dispatchId: "one" },
                { slotNo: 2, dispatchId: "two" },
              ],
            },
          }
        : undefined,
  });
  await ledger();
  await click(t.orders);
  for (const id of ["approved-a", "approved-b"]) {
    fill(d.orderId, id);
    await click(d.open);
    await click(d.select);
  }
  await click(d.start);
  await screen.findByText(`${d.batchResult} · two`);
  expect(call).toHaveBeenCalledWith(
    expect.objectContaining({
      operation: "DispatchStartBatch",
      body: {
        botId: "muse",
        bindingId: "backend",
        slots: [
          { slotNo: 1, orderId: "approved-a", expectedDigest: digest, expectedRevision: 6 },
          { slotNo: 2, orderId: "approved-b", expectedDigest: digest, expectedRevision: 6 },
        ],
      },
    })
  );
});

it("records the original command and blocks a repeat after a direct partial even when pending lookup fails", async () => {
  const { apply, resolve, read } = mount();
  await ledger();
  await click(t.next);
  apply.mockImplementation(async () => {
    read.mockRejectedValue(new Error("unavailable"));
    return { state: "partial", deliveryOid: dest, proofDigest: digest };
  });
  await click("重新核对并应用");
  await screen.findByText(/处理未决回执/);
  const original = apply.mock.calls[0][1];
  expect(screen.queryByText("重新核对并应用")).toBeNull();
  resolve.mockResolvedValue({ state: "resolved", deliveryOid: dest, proofDigest: digest });
  await click("记录人工核对");
  await screen.findByText(/已核销 ·/);
  expect(resolve).toHaveBeenCalledWith(8, ref, {
    namespace: "attached",
    commandId: original.commandId,
    proofDigest: digest,
    expectedState: "partial",
  });
  expect(resolve.mock.calls[0][1].commandId).not.toBe(original.commandId);
});

it("revokes a seat using the reviewed binding, then revokes an envelope without execution powers", async () => {
  const { call } = mount({
    access: { missing: { DelegationAuthorize: ["intent"] } },
    handle: (q) => (["RosterUpdate", "DelegationRevoke"].includes(q.operation) ? { data: { state: "revoked" } } : undefined),
  });
  await click(d.title);
  await click(d.seats);
  await click(d.suspend);
  await screen.findByText(t.committed);
  expect(call).toHaveBeenCalledWith(
    expect.objectContaining({
      operation: "RosterUpdate",
      body: expect.objectContaining({ bindingId: "backend", seatId: "engineer", expectedRevision: 7, state: "paused" }),
    })
  );
  await click(d.goals);
  await click(/release-check/);
  await click(d.env);
  fireEvent.click(await screen.findByText(/scope-api/));
  await click(d.revoke);
  expect(call).toHaveBeenCalledWith(
    expect.objectContaining({
      operation: "DelegationRevoke",
      body: { botId: "muse", envelopeId: "scope-api", expectedDigest: digest, expectedRevision: 7, external: false },
    })
  );
});

it("withholds later commands from a 1.21 reader while retaining order replay", async () => {
  const { call } = mount({ access: { version: "1.21", missing: { DispatchStartV2: ["intent"] } } });
  await click(d.title);
  expect(screen.queryByText(d.seats)).toBeNull();
  await click(/release-check/);
  await click(t.orders);
  fill(d.orderId, "approved");
  await click(d.open);
  await screen.findByText(d.noBusiness);
  expect(screen.getByText(d.startOne).closest("button")?.disabled).toBe(true);
  expect(screen.queryByText(d.env)).toBeNull();
  expect(screen.queryByText(d.select)).toBeNull();
  expect(call.mock.calls.some(([q]) => q.operation === "DispatchMerges")).toBe(false);
});

it("rereads the same manually inspected receipt ID after completion", async () => {
  let completed = false;
  const { call, apply, confirm } = mount({
    handle: (q) =>
      q.operation === "DispatchMerges"
        ? { data: { items: [] } }
        : q.operation === "DispatchGet" && !completed
          ? {
              data: {
                ...identity,
                bindingId: "backend",
                dispatchId: "dispatch-review",
                orderId: "order-review",
                state: "running",
              },
            }
          : undefined,
  });
  const jobReads = () => call.mock.calls.filter(([q]) => q.operation === "DispatchGet");
  await click(d.title);
  await click(/release-check/);
  await screen.findByLabelText(t.dispatchRef);
  fill(t.dispatchRef, "dispatch-review");
  await click(d.prove);
  await screen.findByText("refs/heads/main");
  expect(screen.getByText(d.unsealed)).toBeTruthy();
  expect(screen.queryByText(d.files)).toBeNull();
  expect(jobReads()).toHaveLength(1);

  completed = true;
  await click(d.prove);
  await screen.findByText(d.files);
  expect(screen.getByText("b".repeat(40))).toBeTruthy();
  expect(jobReads()).toHaveLength(2);
  expect(call.mock.calls.every(([q]) => !q.commandId)).toBe(true);
  expect(confirm).not.toHaveBeenCalled();
  expect(apply).not.toHaveBeenCalled();
});

it("labels terminal publication states superseded_base and conflict without offering publication actions", async () => {
  expect(deliveryState("superseded_base")).toBe("引用已前移");
  expect(deliveryState("conflict")).toBe("合流冲突");
  const terminal = (state: "superseded_base" | "conflict", mergeId: string) => ({
    ...identity,
    dispatchId: "dispatch-review",
    mergeId,
    sourceCommit: "b".repeat(40),
    expectedOldOid: base,
    targetRef: "refs/lcx/delivery/release-check",
    state,
    revision: 9,
    fence: 2,
    expiryMs: 0,
    verifyMs: 0,
  });
  mount({
    handle: (q) =>
      q.operation === "DispatchMerges"
        ? { data: { items: [terminal("superseded_base", "merge-superseded"), terminal("conflict", "merge-conflict")] } }
        : undefined,
  });
  await ledger();
  expect((await screen.findAllByText("引用已前移")).length).toBe(2);
  expect(screen.queryByRole("button", { name: d.publish })).toBeNull();
  expect(screen.queryByRole("button", { name: d.cancelPublish })).toBeNull();
  await click(/合流冲突/);
  expect((await screen.findAllByText("合流冲突")).length).toBe(2);
  expect(screen.queryByRole("button", { name: d.publish })).toBeNull();
  expect(screen.queryByRole("button", { name: d.cancelPublish })).toBeNull();
});
