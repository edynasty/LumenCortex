import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ComponentProps } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { MuseContext, useMuseController, type MuseController } from "../../app/hooks/useMuse";
import { bridge } from "../../lib/bridge";
import type { GoalView, MuseAccess, MuseRequest, MuseResponse } from "../../lib/muse-types";
import { GoalPanel } from "./GoalPanel";
import { museCopy as t } from "./copy";

const draft = { botId: "muse", goalId: "goal-a", state: "draft", revision: 7 };
const review = "开启持续模式并授权执行";
const objective = "Read the release notes";

function mount(props: Omit<ComponentProps<typeof GoalPanel>, "botId">, override?: (q: MuseRequest, goal: GoalView) => MuseResponse | undefined,
  missing: MuseAccess["missing"] = {}) {
  const access: MuseAccess = { generation: "owner", namespace: "desktop", version: "1.20", missing };
  const connect = vi.fn(async () => {});
  let goal: GoalView = { ...draft, objective, mode: "continuous", acceptance: { requiredKeys: ["result"] }, enabled: false,
    controlSessionId: "control", desired: "draft", specDigest: "digest", fence: 1, policyRevision: 1,
    budget: { limits: { maxAttempts: 3, maxRequests: 12, maxTools: 8, maxActiveMs: 300000, deadlineMs: Date.UTC(2099, 0) },
      attempts: 0, requests: 0, tools: 0, activeMs: 0, unknownRequests: 0, unknownMs: 0, reservedRequests: 0, reservedTools: 0, reservedMs: 0 } };
  const calls: MuseRequest[] = [];
  vi.spyOn(bridge, "museCall").mockImplementation(async q => {
    calls.push(q);
    const reply = override?.(q, goal);
    if (reply) return reply;
    switch (q.operation) {
      case "BotBindingList": return { data: { bindings: [{ bindingId: "repo", workspaceId: "api", state: "active" }] } };
      case "GoalList": return { data: { goals: [] } };
      case "GoalCreate":
        goal = { ...goal, ...q.body, budget: { ...goal.budget, limits: q.body.limits } };
        return { data: draft };
      case "GoalGet": return { data: goal };
      case "GoalDecisions": return { data: { attempts: [] } };
      case "SessionContinuousSet":
        goal = { ...goal, enabled: true, revision: 11 };
        return { data: { ...draft, revision: 11 } };
      case "GoalAuthorize":
        goal = { ...goal, state: "ready", revision: 12 };
        return { data: { ...draft, state: "ready", revision: 12 } };
      case "Receipt": return { data: { phase: "settled", outcome: "succeeded" } };
      default: return { code: "NOT_SUPPORTED" };
    }
  });
  let controller!: MuseController;
  function Harness() {
    controller = useMuseController(access, connect);
    return <MuseContext.Provider value={controller}><GoalPanel botId="muse" {...props} /></MuseContext.Provider>;
  }
  const view = render(<Harness />);
  return { view, calls, commands: () => calls.filter(q => q.commandId), reconcile: () => controller.reconcile() };
}

async function saveDraft() {
  fireEvent.click(screen.getByRole("button", { name: t.createGoal }));
  return screen.findByRole("button", { name: review });
}

afterEach(() => { vi.restoreAllMocks(); sessionStorage.clear(); });

it("creates only the reviewed objective and authorizes only on the second click, using the returned Goal revision", async () => {
  const { commands } = mount({ initialObjective: "Remove this private text" });
  const input = screen.getByLabelText(t.objective);
  expect(input).toHaveValue("Remove this private text");
  expect(commands()).toEqual([]);
  fireEvent.change(input, { target: { value: objective } });
  const before = Date.now();
  fireEvent.click(screen.getByRole("button", { name: "标准持续推进 2h" }));
  fireEvent.click(screen.getByText("高级验收契约"));
  fireEvent.change(screen.getByLabelText(t.required), { target: { value: "result， evidence" } });
  const confirm = await saveDraft();
  expect(commands().map(q => q.operation)).toEqual(["GoalCreate"]);
  expect(commands()[0].body).toMatchObject({ botId: "muse", objective, mode: "continuous", acceptance: { requiredKeys: ["result", "evidence"] },
    limits: { maxAttempts: 12, maxRequests: 64, maxTools: 32, maxActiveMs: 1200000 } });
  const create = commands()[0];
  if (create.operation !== "GoalCreate") throw new Error("expected a draft");
  expect(create.body.limits.deadlineMs).toBeGreaterThanOrEqual(before + 7200000 - 1000);
  expect(create.body.limits.deadlineMs).toBeLessThanOrEqual(Date.now() + 7200000 + 1000);
  expect(screen.getByText(objective)).toBeVisible();
  expect(screen.getByText("result, evidence")).toBeVisible();
  fireEvent.click(confirm); fireEvent.click(confirm);
  await screen.findByRole("button", { name: t.pause });
  expect(commands().slice(1)).toMatchObject([
    { operation: "SessionContinuousSet", body: { botId: "muse", goalId: "goal-a", revision: 7, enabled: true } },
    { operation: "GoalAuthorize", body: { botId: "muse", goalId: "goal-a", revision: 11 } },
  ]);
  expect(new Set(commands().map(q => q.commandId)).size).toBe(3);
  expect(JSON.stringify(sessionStorage)).not.toContain(objective);
});

it("requires a real Watch source and event, and preserves a draft without starting it", async () => {
  const { commands } = mount({ initialObjective: "" });
  fireEvent.change(screen.getByLabelText(t.objective), { target: { value: objective } });
  fireEvent.click(screen.getByRole("button", { name: "全天事件巡检 24h" }));
  fireEvent.click(screen.getByRole("button", { name: t.createGoal }));
  expect(commands()).toEqual([]);
  await screen.findByRole("option", { name: "api" });
  fireEvent.change(screen.getByLabelText(t.workspace), { target: { value: "repo" } });
  fireEvent.change(screen.getByLabelText(t.source), { target: { value: "session-a" } });
  fireEvent.change(screen.getByLabelText(t.event), { target: { value: "run.stopped" } });
  await saveDraft();
  fireEvent.click(screen.getByRole("button", { name: "仅保留草稿" }));
  expect(await screen.findByRole("button", { name: t.enableContinuous })).toBeEnabled();
  expect(screen.getByRole("button", { name: t.authorize })).toBeDisabled();
  expect(commands()).toMatchObject([{ operation: "GoalCreate", body: { mode: "watch", source: "session-a", eventType: "run.stopped",
    bindingId: "repo", acceptance: { requiredKeys: ["result"] }, limits: { maxAttempts: 24, maxRequests: 96, maxTools: 48, maxActiveMs: 2400000 } } }]);
});

it.each([
  { name: "a refused change", response: { code: "PRECONDITION_FAILED" } },
  { name: "a missing revision", response: { data: { ...draft, revision: undefined } } },
  { name: "a stale revision", response: { data: draft } },
  { name: "a different goal", response: { data: { ...draft, goalId: "other", revision: 8 } } },
])("never authorizes or replays after $name from SessionContinuousSet", async ({ response }) => {
  const { commands } = mount({ initialObjective: objective }, q => q.operation === "SessionContinuousSet" ? response : undefined);
  const confirm = await saveDraft();
  fireEvent.click(confirm);
  await screen.findByRole("alert");
  expect(confirm).toBeDisabled();
  fireEvent.click(confirm);
  expect(commands().map(q => q.operation)).toEqual(["GoalCreate", "SessionContinuousSet"]);
});

it.each(["GoalCreate", "SessionContinuousSet", "GoalAuthorize"] as const)("does not resume the chain when an uncertain %s receipt settles", async op => {
  const { calls, commands, reconcile } = mount({ initialObjective: objective }, q => {
    if (q.operation === op) return { unconfirmed: true, data: draft };
    if (q.operation === "GoalList") return { data: { goals: [draft] } };
  });
  const submit = screen.getByRole("button", { name: t.createGoal });
  fireEvent.click(submit);
  if (op !== "GoalCreate") fireEvent.click(await screen.findByRole("button", { name: review }));
  await screen.findByRole("alert");
  expect(commands().at(-1)?.operation).toBe(op);
  const original = commands().at(-1)!;
  if (op === "GoalCreate") expect(submit).toBeDisabled();
  expect(JSON.stringify(sessionStorage)).not.toContain(objective);
  await act(reconcile);
  expect(calls).toContainEqual({ operation: "Receipt", generation: "owner", body: { namespace: "desktop", id: original.commandId } });
  if (op === "GoalCreate") {
    expect(await screen.findByText(objective)).toBeVisible();
    expect(submit).not.toBeInTheDocument();
    expect(screen.queryByLabelText(t.objective)).toBeNull();
    expect(screen.getByRole("button", { name: t.authorize })).toBeDisabled();
  } else expect(screen.getByRole("button", { name: review })).toBeDisabled();
  const steps = ["GoalCreate", "SessionContinuousSet", "GoalAuthorize"];
  expect(commands().map(q => q.operation)).toEqual(steps.slice(0, steps.indexOf(op) + 1));
});

it("inspects goals instead of reopening an initial objective when mounted with a pending receipt", async () => {
  const pending = { namespace: "desktop", id: "previous" };
  sessionStorage.setItem("lcx.muse.pending", JSON.stringify(pending));
  const { calls, commands, reconcile } = mount({ initialObjective: "private handoff" }, q =>
    q.operation === "GoalList" ? { data: { goals: [draft] } } : undefined);
  expect(await screen.findByText(objective)).toBeVisible();
  expect(screen.queryByLabelText(t.objective)).toBeNull();
  expect(screen.getByRole("button", { name: t.createGoal })).toBeDisabled();
  await act(reconcile);
  expect(calls).toContainEqual({ operation: "Receipt", generation: "owner", body: pending });
  expect(screen.queryByLabelText(t.objective)).toBeNull();
  expect(screen.getByRole("button", { name: t.authorize })).toBeDisabled();
  fireEvent.click(screen.getByRole("button", { name: t.createGoal }));
  expect(screen.getByLabelText(t.objective)).toHaveValue("");
  expect(commands()).toEqual([]);
});

it("keeps the edited form on a rejected creation and never creates a draft with ambiguous acceptance keys", async () => {
  const { commands } = mount({ initialObjective: objective }, q => q.operation === "GoalCreate" ? { code: "INVALID_ARGUMENT" } : undefined);
  fireEvent.click(screen.getByText("高级验收契约"));
  const keys = screen.getByLabelText(t.required);
  const submit = screen.getByRole("button", { name: t.createGoal });
  fireEvent.change(keys, { target: { value: "output,output" } });
  fireEvent.click(submit);
  expect(commands()).toEqual([]);
  expect(screen.getByRole("alert")).toHaveTextContent("不得重复");
  fireEvent.change(keys, { target: { value: "output" } });
  fireEvent.click(submit);
  await waitFor(() => expect(submit).toBeEnabled());
  expect(screen.getByLabelText(t.objective)).toHaveValue(objective);
  expect(keys).toHaveValue("output");
  expect(commands().map(q => q.operation)).toEqual(["GoalCreate"]);
});

it("leaves the enabled draft for manual review if authorization fails and does not repeat the policy change", async () => {
  const { commands } = mount({ initialObjective: objective }, q => q.operation === "GoalAuthorize" ? { code: "CONFLICT" } : undefined);
  fireEvent.click(await saveDraft());
  await screen.findByRole("alert");
  fireEvent.click(screen.getByRole("button", { name: "查看目标" }));
  expect(await screen.findByRole("button", { name: t.disableContinuous })).toBeEnabled();
  expect(screen.getByRole("button", { name: t.authorize })).toBeEnabled();
  expect(commands().map(q => q.operation)).toEqual(["GoalCreate", "SessionContinuousSet", "GoalAuthorize"]);
});

it("requires review of the exact created revision, never a replacement from a later read", async () => {
  const { commands } = mount({ initialObjective: objective }, (q, goal) => q.operation === "GoalGet" ? { data: { ...goal, revision: 8 } } : undefined);
  expect(await saveDraft()).toBeDisabled();
  expect(commands().map(q => q.operation)).toEqual(["GoalCreate"]);
});

it("does not partially enable a goal when the authorization grant is missing", async () => {
  const { commands } = mount({ initialObjective: objective }, undefined, { GoalAuthorize: ["goal.authorize.v1"] });
  expect(await saveDraft()).toBeDisabled();
  expect(screen.getByRole("alert")).toHaveTextContent("goal.authorize.v1");
  expect(commands().map(q => q.operation)).toEqual(["GoalCreate"]);
});

it("opens the linked goal outside the current list page and jumps only to its own pending card", async () => {
  const onCard = vi.fn();
  const { calls, commands } = mount({ initialGoalId: "goal-a", onCard }, (q, goal) => {
    if (q.operation === "GoalList") return { data: { goals: [{ ...draft, goalId: "other" }] } };
    if (q.operation === "GoalGet") return { data: { ...goal, state: "awaiting_card" } };
    if (q.operation === "CardList") return q.body.after === "batch-b" ? { data: { cards: [{ goalId: "goal-a", id: "card-a", state: "pending" }], next: "batch-c" } }
      : { data: { cards: [{ goalId: "other", id: "wrong", state: "pending" }], next: "batch-b" } };
  });
  fireEvent.click(await screen.findByRole("button", { name: "查看待办" }));
  expect(onCard).toHaveBeenCalledWith("card-a");
  expect(calls.filter(q => q.operation === "CardList").map(q => q.body.after)).toEqual([undefined, "batch-b"]);
  expect(calls.find(q => q.operation === "GoalGet")?.body).toEqual({ botId: "muse", goalId: "goal-a" });
  expect(commands()).toEqual([]);
});

it("jumps to the active dispatch for the selected goal only", async () => {
  const onDispatch = vi.fn();
  mount({ initialGoalId: "goal-a", onDispatch }, (q, goal) => {
    if (q.operation === "GoalGet") return { data: { ...goal, state: "waiting_dispatch" } };
    if (q.operation === "DispatchList") return q.body.cursor === "page-two" ? { data: { items: [{ goalId: "goal-a", dispatchId: "active", state: "running" }] } }
      : { data: { nextCursor: "page-two", items: [
        { goalId: "goal-a", dispatchId: "closed", resultId: "done" },
        { goalId: "other", dispatchId: "sibling", state: "running" },
      ] } };
  });
  fireEvent.click(await screen.findByRole("button", { name: "查看派活" }));
  expect(onDispatch).toHaveBeenCalledWith("active");
});
