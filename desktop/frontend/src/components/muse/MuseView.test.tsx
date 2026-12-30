import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { bridge } from "../../lib/bridge";
import type { CardView, DispatchView, MuseAccess, MuseRequest, MuseResponse } from "../../lib/muse-types";
import { MuseView } from "./MuseView";
import { museCopy as t } from "./copy";

const access: MuseAccess = { generation: "one", namespace: "owner-A", version: "1.18", missing: {} };
const bot = { botId: "muse", displayName: "Private Home", enabled: true, state: "ready" };
const card: CardView = { botId: "muse", id: "card-a", sessionId: "s", revision: 7, digest: "approved-digest", state: "pending", expiresMs: Date.UTC(2099, 0),
  spec: { kind: "choice", title: "review target", options: [{ id: "repo", label: "Only the current project" }], expiresInSeconds: 60 } };

function mount(overrides: (q: MuseRequest) => Promise<MuseResponse> | undefined, initialObjective?: string) {
  const connect = vi.spyOn(bridge, "museAccess").mockResolvedValue(access);
  const call = vi.spyOn(bridge, "museCall").mockImplementation(async q => {
    const custom = overrides(q);
    if (custom) return custom;
    switch (q.operation) {
      case "BotList": return { data: { bots: [bot] } };
      case "BotChatList": return { data: { chats: [main] } };
      case "BotChatHistory": return { data: { chat: main, messages: [] } };
      case "GoalList": return { data: { goals: [] } };
      case "CardList": return { data: { cards: [card] } };
      case "BotMemoryGet": return { data: { digest: "v1", content: "private text" } };
      case "BotBindingList": return { data: { bindings: [] } };
      case "Workspaces": return { data: [] };
      default: return { code: "NOT_SUPPORTED" };
    }
  });
  const consumed = vi.fn();
  const { rerender } = render(<MuseView initialObjective={initialObjective} onObjectiveConsumed={consumed} />, { reactStrictMode: true });
  return { call, connect, consumed, rerender };
}

afterEach(() => { vi.restoreAllMocks(); sessionStorage.clear(); });

const main = { chatId: "main", revision: 1, title: "Main", archived: false };

it("keeps a blocked side chat available only for archiving and private deletion", async () => {
  let side = { ...main, chatId: "side", bindingId: "bound", bindingState: "blocked", title: "Private project" };
  let deleted = false;
  const { call } = mount(q => {
    if (q.operation === "BotChatList") return Promise.resolve({ data: { chats: deleted ? [main] : [main, side] } });
    if (q.operation === "BotChatHistory" && (q.body as { chatId: string }).chatId === "side") return Promise.resolve({ data: { chat: side, messages: [] } });
    if (q.operation === "BotChatArchive") {
      side = { ...side, archived: true, revision: 2 };
      return Promise.resolve({ data: side });
    }
    if (q.operation === "BotChatDelete") { deleted = true; return Promise.resolve({ data: side }); }
  });
  await screen.findByRole("option", { name: `Private project · ${t.bindingLost}` });
  fireEvent.change(screen.getByRole("combobox", { name: t.talk }), { target: { value: "side" } });
  expect(await screen.findByText(t.bindingLostHint)).toBeVisible();
  expect(await screen.findByLabelText(t.compose)).toBeDisabled();
  expect(screen.getByRole("button", { name: t.send })).toBeDisabled();
  fireEvent.click(await screen.findByRole("button", { name: t.archive }));
  expect(await screen.findByRole("button", { name: t.restore })).toBeDisabled();
  const purge = screen.getByRole("button", { name: t.purge });
  expect(purge).toBeEnabled();
  vi.spyOn(window, "confirm").mockReturnValue(true);
  fireEvent.click(purge);
  await waitFor(() => expect(screen.getByRole("combobox", { name: t.talk })).toHaveValue("main"));
  expect(call.mock.calls.map(([q]) => q).filter(q => q.commandId)).toMatchObject([
    { operation: "BotChatArchive", body: { chatId: "side", archived: true, expectedRevision: 1 } },
    { operation: "BotChatDelete", body: { chatId: "side", expectedRevision: 2 } },
  ]);
});

it("reconciles a lost chat send against the Home and its original receipt, not a second turn", async () => {
  let sent = false;
  const { call } = mount(q => {
    if (q.operation === "BotChatSend") { sent = true; return Promise.reject(new Error("disconnected")); }
    if (q.operation === "Receipt") return Promise.resolve({ data: { phase: "settled", outcome: "succeeded" } });
    if (sent && q.operation === "BotChatHistory") return Promise.resolve({ data: { chat: { ...main, state: "running", turnId: "real-turn" }, step: 3, tool: "read_skill",
      messages: [{ seq: 1, role: "user", text: "long private task" }, { seq: 2, role: "assistant", text: "working" }] } });
  });
  fireEvent.change(await screen.findByLabelText(t.compose), { target: { value: "long private task" } });
  fireEvent.click(screen.getByRole("button", { name: t.send }));
  fireEvent.click(await screen.findByRole("button", { name: t.reconcile }));
  await screen.findByText("working");
  expect(screen.getByText(`${t.executing} · ${t.step(3)} · read_skill`)).toBeVisible();
  expect(screen.getByRole("button", { name: t.send })).toBeDisabled();
  expect(screen.queryByLabelText(t.turnId)).toBeNull();
  const sends = call.mock.calls.filter(([r]) => r.operation === "BotChatSend");
  expect(sends).toHaveLength(1);
  expect(sends[0][0].body).toEqual({ botId: "muse", chatId: "main", input: "long private task" });
  expect(call.mock.calls.find(([r]) => r.operation === "Receipt")?.[0].body).toEqual({ namespace: access.namespace, id: sends[0][0].commandId });
});

it("follows an exact tool link outside the list and passes only the typed objective to an unsubmitted goal", async () => {
  const { call } = mount(q => {
    if (q.operation === "BotChatHistory") return Promise.resolve({ data: { chat: main, messages: [
      { seq: 1, role: "assistant", tool: "show_card", cardId: "elsewhere", text: "separate question" },
      { seq: 2, role: "assistant", tool: "propose_routine", routineId: "review" },
    ] } });
    if (q.operation === "CardGet") return Promise.resolve({ data: { ...card, id: "elsewhere", spec: { ...card.spec, title: "linked decision" } } });
    if (q.operation === "RoutineGet") return Promise.resolve({ data: { id: "review", botId: "muse", state: "proposed", spec: { title: "weekly contract", trigger: {}, limits: { deadlineMs: Date.UTC(2099, 1) }, acceptance: {} } } });
  });
  fireEvent.click(await screen.findByRole("button", { name: t.cardLink }));
  await screen.findByText("linked decision");
  expect(screen.queryByText("review target")).toBeNull();
  expect(call.mock.calls.find(([r]) => r.operation === "CardGet")?.[0].body).toEqual({ botId: "muse", cardId: "elsewhere" });
  fireEvent.click(screen.getByRole("button", { name: t.tabs.bot }));
  fireEvent.click(await screen.findByRole("button", { name: t.routineLink }));
  await screen.findByText("weekly contract");
  fireEvent.click(screen.getByRole("button", { name: t.tabs.bot }));
  fireEvent.change(await screen.findByLabelText(t.compose), { target: { value: "check my release" } });
  fireEvent.click(screen.getByRole("button", { name: t.goalLink }));
  expect(await screen.findByLabelText(t.objective)).toHaveValue("check my release");
  expect(call.mock.calls.some(([r]) => r.commandId)).toBe(false);
});

it("takes new handoffs on an open Muse tab without replaying an acknowledged draft", async () => {
  const { rerender, consumed, call } = mount(() => undefined);
  await screen.findByLabelText(t.compose);
  const deliver = (initialObjective?: string) => rerender(<MuseView initialObjective={initialObjective} onObjectiveConsumed={consumed} />);
  deliver("first task");
  expect(await screen.findByLabelText(t.objective)).toHaveValue("first task");
  deliver();
  fireEvent.change(screen.getByLabelText(t.objective), { target: { value: "edited task" } });
  deliver();
  expect(screen.getByLabelText(t.objective)).toHaveValue("edited task");
  deliver("second task");
  expect(await screen.findByLabelText(t.objective)).toHaveValue("second task");
  deliver();
  expect(consumed).toHaveBeenCalledTimes(2);
  expect(call.mock.calls.some(([q]) => q.commandId)).toBe(false);
});

it("consumes a goal handoff once across CONNECTION_CHANGED, authority rotation and receipt settlement", async () => {
  const original = "original private task";
  const edited = "reviewed private task";
  const { call, connect, consumed } = mount(q => {
    if (q.operation === "GoalCreate") return Promise.resolve({ code: "CONNECTION_CHANGED", unconfirmed: true });
    if (q.operation === "Receipt") return Promise.resolve({ data: { phase: "settled", outcome: "succeeded" } });
  }, original);
  const input = await screen.findByLabelText(t.objective);
  expect(input).toHaveValue(original);
  expect(consumed).toHaveBeenCalledTimes(1);
  fireEvent.change(input, { target: { value: edited } });
  connect.mockResolvedValue({ ...access, generation: "two" });
  fireEvent.click(screen.getByRole("button", { name: t.createGoal }));
  const commands = () => call.mock.calls.map(([q]) => q).filter(q => q.commandId);
  expect(await screen.findByText(t.empty)).toBeVisible();
  expect(commands()).toMatchObject([{ operation: "GoalCreate", generation: "one", body: { objective: edited } }]);
  expect(JSON.stringify(sessionStorage)).not.toContain("private task");
  expect(screen.queryByLabelText(t.objective)).toBeNull();
  expect(screen.getByRole("button", { name: t.createGoal })).toBeDisabled();
  fireEvent.click(screen.getByRole("button", { name: t.reconcile }));
  await screen.findByText(t.receipt + t.state("succeeded"));
  expect(call).toHaveBeenCalledWith({ generation: "two", operation: "Receipt", body: { namespace: access.namespace, id: commands()[0].commandId } });
  expect(screen.queryByLabelText(t.objective)).toBeNull();
  expect(screen.getByRole("button", { name: t.tabs.goals })).toHaveAttribute("aria-current", "page");
  connect.mockResolvedValue({ ...access, generation: "three", namespace: "owner-B" });
  fireEvent.focus(window);
  await waitFor(() => expect(call.mock.calls.some(([q]) => q.generation === "three" && q.operation === "BotList")).toBe(true));
  expect(await screen.findByText(t.empty)).toBeVisible();
  expect(screen.queryByLabelText(t.objective)).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: t.createGoal }));
  expect(screen.getByLabelText(t.objective)).toHaveValue("");
  expect(consumed).toHaveBeenCalledTimes(1);
  expect(commands().map(q => q.operation)).toEqual(["GoalCreate"]);
});

it("drops a pending handoff even if reconciliation finishes before the bot list loads", async () => {
  const bots = Promise.withResolvers<MuseResponse>();
  sessionStorage.setItem("lcx.muse.pending", JSON.stringify({ namespace: access.namespace, id: "previous" }));
  const { call, consumed } = mount(q => {
    if (q.operation === "BotList") return bots.promise;
    if (q.operation === "Receipt") return Promise.resolve({ data: { phase: "settled", outcome: "succeeded" } });
  }, "private handoff");
  fireEvent.click(await screen.findByRole("button", { name: t.reconcile }));
  await screen.findByText(t.receipt + t.state("succeeded"));
  await act(async () => { bots.resolve({ data: { bots: [bot] } }); await bots.promise; });
  expect(await screen.findByRole("button", { name: t.tabs.goals })).toHaveAttribute("aria-current", "page");
  expect(screen.queryByLabelText(t.objective)).toBeNull();
  expect(consumed).toHaveBeenCalledTimes(1);
  expect(call.mock.calls.some(([q]) => q.commandId)).toBe(false);
});

it("keeps side chats separate, confirms privacy deletion and uses the archived revision", async () => {
  const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
  let side = { chatId: "side_one", title: "review", archived: false, revision: 1 };
  let created = false;
  const { call } = mount(q => {
    if (q.operation === "BotChatList" && created) return Promise.resolve({ data: { chats: [main, side] } });
    if (q.operation === "BotChatCreate") { created = true; return Promise.resolve({ data: { chatId: side.chatId, revision: 1 } }); }
    if (q.operation === "BotChatHistory" && "chatId" in q.body && q.body.chatId === side.chatId) return Promise.resolve({ data: { chat: side, messages: [{ seq: 1, role: "user", text: "only here" }] } });
    if (q.operation === "BotChatArchive") { side = { ...side, archived: true, revision: 2 }; return Promise.resolve({ data: side }); }
    if (q.operation === "BotChatDelete") { created = false; return Promise.resolve({ data: side }); }
  });
  fireEvent.change(await screen.findByLabelText(t.compose), { target: { value: "private main draft" } });
  fireEvent.click(screen.getByRole("button", { name: t.side }));
  fireEvent.change(screen.getByLabelText(t.topic), { target: { value: side.title } });
  fireEvent.click(screen.getByRole("button", { name: t.confirm }));
  await screen.findByText("only here");
  expect(screen.getByLabelText(t.compose)).toHaveValue("");
  fireEvent.click(screen.getByRole("button", { name: t.archive }));
  const remove = await screen.findByRole("button", { name: t.purge });
  expect(screen.queryByLabelText(t.compose)).toBeNull();
  fireEvent.click(remove);
  expect(call.mock.calls.some(([r]) => r.operation === "BotChatDelete")).toBe(false);
  fireEvent.click(remove);
  expect(await screen.findByLabelText(t.compose)).toHaveValue("private main draft");
  expect(confirm).toHaveBeenCalledTimes(2);
  expect(call.mock.calls.find(([r]) => r.operation === "BotChatDelete")?.[0].body).toEqual({ botId: "muse", chatId: "side_one", expectedRevision: 2 });
});

it("sends one exact card decision and reconciles a lost response by its original receipt, never by resubmission", async () => {
  const { call } = mount(q => {
    if (q.operation === "CardAnswer") return Promise.reject(new Error("lost response"));
    if (q.operation === "Receipt") return Promise.resolve({ data: { phase: "settled", outcome: "succeeded" } });
  });
  fireEvent.click(await screen.findByRole("button", { name: /^待办/ }));
  const choose = await screen.findByRole("button", { name: "Only the current project" });
  fireEvent.click(choose); fireEvent.click(choose);
  const lookup = await screen.findByRole("button", { name: t.reconcile });
  expect(choose).toBeDisabled();
  const decisions = call.mock.calls.map(([r]) => r).filter(r => r.operation === "CardAnswer");
  expect(decisions).toHaveLength(1);
  expect(decisions[0].body).toEqual({ botId: "muse", cardId: "card-a", expectedRevision: 7, expectedDecisionDigest: "approved-digest", choiceId: "repo" });
  const saved = JSON.stringify(sessionStorage);
  expect(saved).not.toMatch(/approved-digest|card-a|private text|Only the current project/);
  fireEvent.click(lookup);
  await screen.findByText(t.receipt + t.state("succeeded"));
  expect(call).toHaveBeenCalledWith({ generation: "one", operation: "Receipt", body: { namespace: "owner-A", id: decisions[0].commandId } });
  expect(call.mock.calls.filter(([r]) => r.operation === "CardAnswer")).toHaveLength(1);
});

it("does not report idle or offer a send on the last page while an earlier chat is running", async () => {
  const side = { ...main, chatId: "side_last", title: "Research" };
  mount(q => {
    if (q.operation === "CardList") return Promise.resolve({ data: { cards: [] } });
    if (q.operation === "BotChatList") return Promise.resolve({ data: q.body.after
      ? { chats: [side] } : { chats: [{ ...main, state: "running" }], next: "main" } });
    if (q.operation === "BotChatHistory") return Promise.resolve({ data: { chat: q.body.chatId === "main" ? { ...main, state: "running" } : side, messages: [] } });
  });
  fireEvent.click(await screen.findByRole("button", { name: t.next }));
  await screen.findByRole("option", { name: side.title });
  fireEvent.change(screen.getByRole("combobox", { name: t.talk }), { target: { value: side.chatId } });
  fireEvent.change(await screen.findByLabelText(t.compose), { target: { value: "wait for previous work" } });
  expect(await screen.findByText(`${t.executing} · ${t.main}`)).toBeVisible();
  expect(screen.getByRole("button", { name: t.send })).toBeDisabled();
});

it("discards delayed private data when focus returns with a different authority generation", async () => {
  const slow = Promise.withResolvers<MuseResponse>();
  const { call, connect } = mount(q => q.operation === "BotMemoryGet" ? slow.promise : undefined);
  await waitFor(() => expect(call.mock.calls.some(([r]) => r.operation === "BotMemoryGet")).toBe(true));
  connect.mockResolvedValue({ ...access, generation: "two", missing: { BotList: ["bot.inspect.v1"] } });
  fireEvent.focus(window);
  await screen.findByText(t.unauthorized);
  await act(async () => { slow.resolve({ data: { content: "old memory", digest: "old" } }); await slow.promise; });
  expect(screen.queryByText("old memory")).not.toBeInTheDocument();
  expect(screen.queryByText(bot.displayName)).not.toBeInTheDocument();
  expect(call.mock.calls.some(([r]) => r.generation === "two")).toBe(false);
});

it("keeps a conflicted memory draft instead of rebasing it onto the new digest", async () => {
  let moved = false;
  const { call } = mount(q => {
    if (q.operation === "BotMemoryUpdate") { moved = true; return Promise.resolve({ code: "PRECONDITION_FAILED" }); }
    if (moved && q.operation === "BotMemoryGet") return Promise.resolve({ data: { content: "from another window", digest: "v2" } });
  });
  const field = await screen.findByDisplayValue("private text");
  fireEvent.change(field, { target: { value: "my unsaved draft" } });
  fireEvent.click(screen.getByRole("button", { name: t.save }));
  await screen.findByText(t.conflict);
  expect(field).toHaveValue("my unsaved draft");
  expect(screen.getByText("from another window")).toBeVisible();
  expect(screen.getByRole("button", { name: t.save })).toBeDisabled();
  expect(call.mock.calls.find(([r]) => r.operation === "BotMemoryUpdate")?.[0].body).toMatchObject({ expectedDigest: "v1" });
});

it("answers only the foreground ACP fence and never submits a card, command retry, or unsupported steer", async () => {
  const target = { sessionId: "session", runId: "run-one", epoch: 3, workspaceId: "workspace", checkoutId: "checkout", incarnation: "db" };
  const job: DispatchView = { dispatchId: "job", orderId: "o", harness: "omp", bindingId: "b", goalId: "g", state: "running", controlRevision: 1,
    startedMs: 1, deadlineMs: Date.UTC(2099, 0), target, permission: { permissionId: "live", title: "review access", options: ["reject_once"], target, fence: 5 } };
  const { call } = mount(q => {
    if (q.operation === "DispatchList") return Promise.resolve({ data: { items: [job] } });
    if (q.operation === "DispatchGet") return Promise.resolve({ data: job });
    if (q.operation === "DispatchAnswerPermission") return Promise.reject(new Error("disconnected"));
  });
  fireEvent.click(await screen.findByRole("button", { name: t.tabs.dispatch }));
  fireEvent.click(await screen.findByText("omp · job"));
  const deny = await screen.findByRole("button", { name: t.deny });
  expect(screen.queryByRole("button", { name: t.allow })).toBeNull();
  expect(screen.getByText(t.noSteer)).toBeVisible();
  fireEvent.click(deny);
  await screen.findByText(t.liveLost);
  const request = call.mock.calls.find(([r]) => r.operation === "DispatchAnswerPermission")?.[0];
  expect(request?.commandId).toBeUndefined();
  expect(request?.body).toEqual({ botId: "muse", dispatchId: "job", sessionId: "session", runId: "run-one", epoch: 3, fence: 5, permissionId: "live", decision: "reject_once" });
  expect(sessionStorage.length).toBe(0);
  expect(call.mock.calls.some(([r]) => r.operation === "CardAnswer" || r.operation === "Receipt")).toBe(false);
});
