import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { bridge } from "../../lib/bridge";
import type { CardView, DispatchView, MuseAccess, MuseRequest, MuseResponse } from "../../lib/muse-types";
import { MuseView } from "./MuseView";
import { museCopy as t } from "./copy";

const access: MuseAccess = { generation: "one", namespace: "owner-A", version: "1.18", missing: {} };
const bot = { botId: "muse", displayName: "Private Home", enabled: true, revision: 2, state: "ready" };
const card: CardView = { botId: "muse", id: "card-a", sessionId: "s", revision: 7, digest: "approved-digest", state: "pending", expiresMs: Date.UTC(2099, 0),
  spec: { kind: "choice", title: "review target", options: [{ id: "repo", label: "Only the current project" }], expiresInSeconds: 60 } };

function mount(overrides: (q: MuseRequest) => Promise<MuseResponse> | undefined, initialObjective?: string) {
  const connect = vi.spyOn(bridge, "museAccess").mockResolvedValue(access);
  const call = vi.spyOn(bridge, "museCall").mockImplementation(async q => {
    const custom = overrides(q);
    if (custom) return custom;
    switch (q.operation) {
      case "BotList": return { data: { bots: [bot] } };
      case "BotChatList": return { data: { busy: false, chats: [main] } };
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

afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); sessionStorage.clear(); });

const main = { chatId: "main", revision: 1, title: "Main", archived: false };

function chatViewport() {
  vi.useFakeTimers();
  vi.spyOn(document, "hasFocus").mockReturnValue(true);
  // jsdom has no layout. Each message is taller than the viewport so a stale
  // scroll position cannot look pinned after another message arrives.
  vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(100);
  vi.spyOn(Element.prototype, "scrollHeight", "get").mockImplementation(function (this: Element) {
    return this.childElementCount * 160;
  });
  return (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
}

const messages = (count: number, first = 1) => Array.from({ length: count }, (_, i) => ({ seq: first + i, role: "assistant", text: `Message ${first + i}` }));
const bottom = (log: HTMLElement) => log.scrollHeight - log.clientHeight;

it("follows Muse polls only within 24px of the previous bottom and resumes when re-pinned", async () => {
  const tick = chatViewport();
  let count = 3;
  mount(q => {
    if (q.operation === "BotChatHistory") return Promise.resolve({ data: { chat: main, messages: messages(count) } });
  });
  await tick(0);
  const log = screen.getByRole("log", { name: t.main });
  const append = async () => {
    count++;
    await tick(3000);
    expect(log).toHaveTextContent(`Message ${count}`);
  };
  expect(log.scrollTop).toBeGreaterThanOrEqual(bottom(log));
  await append();
  expect(log.scrollTop).toBeGreaterThanOrEqual(bottom(log));

  const reading = bottom(log) - 25;
  fireEvent.scroll(log, { target: { scrollTop: reading } });
  await append();
  expect(log.scrollTop).toBe(reading);
  fireEvent.scroll(log, { target: { scrollTop: bottom(log) - 24 } });
  await append();
  expect(log.scrollTop).toBeGreaterThanOrEqual(bottom(log));
});

it("starts history at the top, preserves its reading position and follows delayed latest, chat and Bot loads", async () => {
  const tick = chatViewport();
  const side = { ...main, chatId: "side", title: "Research" };
  const other = { ...bot, botId: "other", displayName: "Other" };
  let pending = Promise.withResolvers<MuseResponse>();
  mount(q => {
    if (q.operation === "BotList") return Promise.resolve({ data: { bots: [bot, other] } });
    if (q.operation === "BotChatList") return Promise.resolve({ data: { busy: false, chats: [main, side] } });
    if (q.operation === "BotChatHistory") return pending.promise;
  });
  const load = async (chat = main, older = false, count = 3) => {
    const response = pending;
    pending = Promise.withResolvers<MuseResponse>();
    await act(async () => { response.resolve({ data: { chat, messages: messages(count, older ? 1 : 10), next: older ? undefined : 10 } }); });
    return screen.getByRole("log", { name: chat === main ? t.main : chat.title });
  };
  await tick(0);
  const first = await load();
  fireEvent.scroll(first, { target: { scrollTop: 50 } });
  fireEvent.click(screen.getByRole("button", { name: t.older }));
  expect(screen.queryByRole("log")).toBeNull();
  const older = await load(main, true);
  expect(older.scrollTop).toBe(0);
  fireEvent.scroll(older, { target: { scrollTop: 120 } });
  await tick(3000);
  const refreshed = await load(main, true, 4);
  expect(refreshed).toHaveTextContent("Message 4");
  expect(refreshed.scrollTop).toBe(120);

  fireEvent.click(screen.getByRole("button", { name: t.latest }));
  expect(screen.queryByRole("log")).toBeNull();
  const latest = await load();
  expect(latest.scrollTop).toBeGreaterThanOrEqual(bottom(latest));
  fireEvent.scroll(latest, { target: { scrollTop: 50 } });
  fireEvent.change(screen.getByRole("combobox", { name: t.talk }), { target: { value: side.chatId } });
  expect(screen.queryByRole("log")).toBeNull();
  const research = await load(side);
  expect(research.scrollTop).toBeGreaterThanOrEqual(bottom(research));
  fireEvent.scroll(research, { target: { scrollTop: 50 } });
  fireEvent.change(screen.getByRole("combobox", { name: t.bot }), { target: { value: other.botId } });
  await tick(0);
  expect(screen.queryByRole("log")).toBeNull();
  const switched = await load();
  expect(switched.scrollTop).toBeGreaterThanOrEqual(bottom(switched));
});

it("keeps a blocked side chat available only for archiving and private deletion", async () => {
  let side = { ...main, chatId: "side", bindingId: "bound", bindingState: "blocked", title: "Private project" };
  let deleted = false;
  const { call } = mount(q => {
    if (q.operation === "BotChatList") return Promise.resolve({ data: { busy: false, chats: deleted ? [main] : [main, side] } });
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
    if (sent && q.operation === "BotChatList") return Promise.resolve({ data: { busy: true, chats: [main], runningChat: { ...main, state: "running", turnId: "real-turn" } } });
    if (sent && q.operation === "BotChatHistory") return Promise.resolve({ data: { chat: { ...main, state: "running", turnId: "real-turn" }, step: 3, tool: "read_skill",
      messages: [{ seq: 1, role: "user", text: "long private task" }, { seq: 2, role: "assistant", text: "working" }] } });
  });
  fireEvent.change(await screen.findByLabelText(t.compose), { target: { value: "long private task" } });
  fireEvent.click(screen.getByRole("button", { name: t.send }));
  fireEvent.click(await screen.findByRole("button", { name: t.reconcile }));
  await screen.findByText("working");
  expect(screen.getByText(`${t.executing} · ${t.step(3)} · read_skill`)).toBeVisible();
  expect(screen.getByLabelText(t.compose)).toHaveValue("");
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
    if (q.operation === "BotChatList" && created) return Promise.resolve({ data: { busy: false, chats: [main, side] } });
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
  fireEvent.change(screen.getByLabelText(t.compose), { target: { value: "private side draft" } });
  fireEvent.click(screen.getByRole("button", { name: t.tabs.notifications }));
  fireEvent.click(screen.getByRole("button", { name: t.tabs.bot }));
  expect(await screen.findByLabelText(t.compose)).toHaveValue("private side draft");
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
  const runningChat = { ...main, state: "running", turnId: "turn-main" };
  const { call } = mount(q => {
    if (q.operation === "CardList") return Promise.resolve({ data: { cards: [] } });
    if (q.operation === "BotChatList") return Promise.resolve({ data: q.body.after
      ? { busy: true, runningChat, chats: [side] } : { busy: true, runningChat, chats: [runningChat], next: "main" } });
    if (q.operation === "BotChatHistory") return Promise.resolve({ data: { chat: q.body.chatId === "main" ? { ...main, state: "running" } : side, messages: [] } });
  });
  fireEvent.click(await screen.findByRole("button", { name: t.next }));
  await screen.findByRole("option", { name: side.title });
  fireEvent.change(screen.getByRole("combobox", { name: t.talk }), { target: { value: side.chatId } });
  fireEvent.change(await screen.findByLabelText(t.compose), { target: { value: "wait for previous work" } });
  expect(await screen.findByText(`${t.executing} · ${t.main}`)).toBeVisible();
  expect(screen.getByRole("button", { name: t.send })).toBeDisabled();
  const pages = call.mock.calls.flatMap(([q]) => q.operation === "BotChatList" ? [q.body.after] : []);
  expect(pages.filter(cursor => cursor !== "")).toEqual(["main"]);
  expect(pages.at(-1)).toBe("main");
});

it.each([
  { goals: { goals: [] }, cards: { cards: [] }, expected: t.idle },
  { goals: { goals: [], next: "more" }, cards: { cards: [] }, expected: t.statusUnknown },
  { goals: { goals: [] }, cards: { cards: [], next: "more" }, expected: t.statusUnknown },
  { goals: null, cards: { cards: [] }, expected: t.statusUnknown },
  { goals: { goals: [] }, cards: null, expected: t.statusUnknown },
  { goals: { goals: [{ goalId: "waiting", state: "waiting_dispatch" }], next: "more" }, cards: { cards: [] }, expected: t.dispatchPending },
  { goals: { goals: [{ goalId: "waiting", state: "waiting_dispatch" }] }, cards: { cards: [card], next: "more" }, expected: t.decisionPending },
])("reports $expected for Home goals=$goals and cards=$cards", async ({ goals, cards, expected }) => {
  mount(q => {
    if (q.operation === "GoalList") return Promise.resolve(goals ? { data: goals } : { code: "UNAVAILABLE" });
    if (q.operation === "CardList") return Promise.resolve(cards ? { data: cards } : { code: "UNAVAILABLE" });
  });
  await screen.findByLabelText(t.compose);
  expect(screen.getByText(expected)).toBeVisible();
});

it.each(["BotChatList", "BotChatHistory"])("keeps %s usable on focus but never lets focus bypass a forced reload", async operation => {
  const focus = Promise.withResolvers<MuseResponse>();
  const reload = Promise.withResolvers<MuseResponse>();
  const latest = Promise.withResolvers<MuseResponse>();
  let pending: Promise<MuseResponse> | undefined;
  mount(q => {
    if (q.operation === "CardList") return Promise.resolve({ data: { cards: [] } });
    if (q.operation === operation) return pending;
  });
  fireEvent.change(await screen.findByLabelText(t.compose), { target: { value: "keep typing" } });
  const send = screen.getByRole("button", { name: t.send });
  pending = focus.promise;
  await act(async () => { fireEvent.focus(window); });
  expect(screen.getByText(t.idle)).toBeVisible();
  expect(send).toBeEnabled();
  pending = reload.promise;
  await act(async () => { fireEvent.click(screen.getByRole("button", { name: t.refresh })); });
  expect(screen.getByText(t.statusUnknown)).toBeVisible();
  expect(send).toBeDisabled();
  pending = latest.promise;
  await act(async () => { fireEvent.focus(window); });
  const idle = { data: operation === "BotChatList" ? { busy: false, chats: [main] } : { chat: main, messages: [] } };
  await act(async () => { reload.resolve(idle); focus.resolve(idle); });
  expect(screen.getByText(t.statusUnknown)).toBeVisible();
  expect(send).toBeDisabled();
  await act(async () => { latest.resolve(idle); });
  expect(screen.getByText(t.idle)).toBeVisible();
  expect(send).toBeEnabled();
  expect(screen.getByLabelText(t.compose)).toHaveValue("keep typing");
});

it("keeps an old draft fenced until a forced reload confirms the Bot revision", async () => {
  const bots = Promise.withResolvers<MuseResponse>();
  let refreshing = false;
  mount(q => {
    if (q.operation === "CardList") return Promise.resolve({ data: { cards: [] } });
    if (refreshing && q.operation === "BotList") return bots.promise;
  });
  fireEvent.change(await screen.findByLabelText(t.compose), { target: { value: "only for this main" } });
  refreshing = true;
  await act(async () => { fireEvent.click(screen.getByRole("button", { name: t.refresh })); });
  expect(screen.getByRole("button", { name: t.send })).toBeDisabled();
  expect(screen.getByText(t.statusUnknown)).toBeVisible();
  await act(async () => { bots.resolve({ data: { bots: [{ ...bot, revision: bot.revision + 2 }] } }); });
  expect(screen.getByLabelText(t.compose)).toHaveValue("");
  expect(screen.getByText(t.idle)).toBeVisible();
});

it.each(["CardList", "GoalList"])("does not use an invalidated %s to infer idle", async operation => {
  const page = Promise.withResolvers<MuseResponse>();
  let refreshing = false;
  mount(q => {
    if (refreshing && q.operation === operation) return page.promise;
    if (q.operation === "CardList") return Promise.resolve({ data: { cards: [] } });
  });
  await screen.findByText(t.idle);
  refreshing = true;
  await act(async () => { fireEvent.click(screen.getByRole("button", { name: t.refresh })); });
  expect(screen.getByText(t.statusUnknown)).toBeVisible();
  const decision = operation === "CardList";
  await act(async () => { page.resolve({ data: decision ? { cards: [card] } : { goals: [{ goalId: "wait", state: "waiting_dispatch" }] } }); });
  expect(screen.getByText(decision ? t.decisionPending : t.dispatchPending)).toBeVisible();
});
it("waits for the post-send slot and fails closed if focus revalidation loses it", async () => {
  const slot = Promise.withResolvers<MuseResponse>();
  let pending: Promise<MuseResponse> | undefined;
  mount(q => {
    if (q.operation === "CardList") return Promise.resolve({ data: { cards: [] } });
    if (q.operation === "BotChatList") return pending;
    if (q.operation === "BotChatSend") return Promise.resolve({ data: { turnId: "accepted", state: "admitted" } });
  });
  const input = await screen.findByLabelText(t.compose);
  const send = screen.getByRole("button", { name: t.send });
  fireEvent.change(input, { target: { value: "first" } });
  pending = slot.promise;
  fireEvent.click(send);
  await waitFor(() => expect(input).toHaveValue(""));
  fireEvent.change(input, { target: { value: "second" } });
  expect(send).toBeDisabled();
  expect(screen.getByText(t.statusUnknown)).toBeVisible();
  await act(async () => { slot.resolve({ data: { busy: false, chats: [main] } }); });
  expect(send).toBeEnabled();
  pending = Promise.resolve({ code: "UNAVAILABLE" });
  await act(async () => { fireEvent.focus(window); });
  expect(screen.getByText(t.statusUnknown)).toBeVisible();
  expect(send).toBeDisabled();
  expect(input).toHaveValue("second");
});

it("polls only the current window and follows the slot, not a stale goal or a later runner's selection", async () => {
  vi.useFakeTimers();
  vi.spyOn(document, "hasFocus").mockReturnValue(true);
  const side = { ...main, chatId: "side_remote", title: "Research", turnId: "remote", state: "running" };
  let slot: { busy: boolean; runningChat?: typeof side } = { busy: false };
  const { call } = mount(q => {
    if (q.operation === "BotChatList") return Promise.resolve({ data: { chats: [main], next: "main", ...slot } });
    if (q.operation === "CardList") return Promise.resolve({ data: { cards: [] } });
    if (q.operation === "GoalList") return Promise.resolve({ data: { goals: [{ goalId: "previous-goal", state: "running" }], next: "older" } });
  });
  await act(async () => { await vi.advanceTimersByTimeAsync(0); });
  const compose = screen.getByLabelText(t.compose);
  const send = screen.getByRole("button", { name: t.send });
  // StrictMode replays mount effects. No initial request may follow a cursor.
  const pages = () => call.mock.calls.flatMap(([q]) => q.operation === "BotChatList" ? [q.body.after] : []);
  expect(pages().every(cursor => cursor === "")).toBe(true);
  call.mockClear();
  fireEvent.change(compose, { target: { value: "not sent" } });
  const tick = async () => act(async () => { await vi.advanceTimersByTimeAsync(5000); });
  await tick();
  expect(screen.getByText(t.statusUnknown)).toBeVisible();
  expect(send).toBeEnabled();
  slot = { busy: true };
  await tick();
  expect(screen.getByText(t.executing)).toBeVisible();
  expect(screen.queryByText(/previous-goal/)).toBeNull();
  expect(send).toBeDisabled();
  slot = { busy: true, runningChat: side };
  await tick();
  expect(screen.getByText(`${t.executing} · ${side.title}`)).toBeVisible();
  expect(send).toBeDisabled();
  expect(screen.getByRole("combobox", { name: t.talk })).toHaveValue("main");
  expect(compose).toHaveValue("not sent");
  slot = { busy: false };
  await tick();
  expect(send).toBeEnabled();
  expect(pages()).toEqual(["", "", "", ""]);
});

it("opens an off-page runner on entry and never attaches a different turn's tool to it", async () => {
  const runningChat = { ...main, chatId: "side_next", title: "Deep dive", turnId: "new", state: "running" };
  const { call } = mount(q => {
    if (q.operation === "BotChatList") return Promise.resolve({ data: { busy: true, runningChat, chats: [main], next: "main" } });
    if (q.operation === "BotChatHistory") return Promise.resolve({ data: { chat: { ...runningChat, turnId: "old" }, messages: [], step: 5, tool: "show_card" } });
  });
  await screen.findByLabelText(t.compose);
  expect(screen.getByText(`${t.executing} · ${runningChat.title}`)).toBeVisible();
  expect(screen.queryByText(/show_card/)).toBeNull();
  expect(call.mock.calls.flatMap(([q]) => q.operation === "BotChatHistory" ? [q.body.chatId] : [])).toEqual([runningChat.chatId]);
});

it("retains unsent text across every Muse tab but not across sends, Bots, generations or leaving Muse", async () => {
  const other = { ...bot, botId: "other", displayName: "Other" };
  const { connect, call, rerender } = mount(q => {
    if (q.operation === "BotList") return Promise.resolve({ data: { bots: [bot, other] } });
    if (q.operation === "BotChatSend") return Promise.resolve({ data: { turnId: "accepted", state: "admitted" } });
  });
  const type = (value: string) => fireEvent.change(screen.getByLabelText(t.compose), { target: { value } });
  await screen.findByLabelText(t.compose);
  type("private unsent text");
  for (const tab of [t.tabs.goals, t.tabs.cards, t.tabs.routines, t.tabs.notifications, t.tabs.dispatch]) {
    fireEvent.click(screen.getByRole("button", { name: new RegExp(`^${tab}`) }));
    expect(screen.queryByLabelText(t.compose)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: t.tabs.bot }));
    expect(screen.getByLabelText(t.compose)).toHaveValue("private unsent text");
  }
  expect(JSON.stringify([localStorage, sessionStorage])).not.toContain("private unsent text");
  fireEvent.click(screen.getByRole("button", { name: t.send }));
  await waitFor(() => expect(screen.getByLabelText(t.compose)).toHaveValue(""));
  expect(call.mock.calls.filter(([q]) => q.operation === "BotChatSend")).toHaveLength(1);
  type("only muse");
  for (const id of [other.botId, bot.botId]) {
    fireEvent.change(screen.getByRole("combobox", { name: t.bot }), { target: { value: id } });
    expect(await screen.findByLabelText(t.compose)).toHaveValue("");
  }
  type("old generation");
  connect.mockResolvedValue({ ...access, generation: "second" });
  fireEvent.focus(window);
  await waitFor(() => expect(screen.getByLabelText(t.compose)).toHaveValue(""));
  type("leaving");
  rerender(<></>);
  rerender(<MuseView />);
  expect(await screen.findByLabelText(t.compose)).toHaveValue("");
});

it("drops the old main draft and history when another client re-enables the same Bot between polls", async () => {
  vi.useFakeTimers();
  vi.spyOn(document, "hasFocus").mockReturnValue(true);
  let revision = bot.revision;
  mount(q => {
    if (q.operation === "BotList") return Promise.resolve({ data: { bots: [{ ...bot, revision }] } });
    if (q.operation === "BotChatHistory") return Promise.resolve({ data: { chat: main, messages: [{ seq: 1, role: "user", text: `revision ${revision}` }] } });
  });
  await act(async () => { await vi.advanceTimersByTimeAsync(0); });
  fireEvent.change(screen.getByLabelText(t.compose), { target: { value: "previous private draft" } });
  fireEvent.click(screen.getByRole("button", { name: t.tabs.notifications }));
  revision += 2;
  await act(async () => { await vi.advanceTimersByTimeAsync(15000); });
  fireEvent.click(screen.getByRole("button", { name: t.tabs.bot }));
  expect(screen.getByText(`revision ${revision}`)).toBeVisible();
  expect(screen.getByLabelText(t.compose)).toHaveValue("");
  expect(screen.getByRole("button", { name: t.send })).toBeDisabled();
});

it("does not assume idle or start scanning when an early 1.20 response lacks the slot", async () => {
  const { call } = mount(q => {
    if (q.operation === "BotChatList") return Promise.resolve({ data: { chats: [main], next: "main" } });
  });
  fireEvent.change(await screen.findByLabelText(t.compose), { target: { value: "keep this draft" } });
  expect(screen.getByText(t.statusUnknown)).toBeVisible();
  expect(screen.getByRole("button", { name: t.send })).toBeDisabled();
  expect(call.mock.calls.some(([q]) => q.operation === "BotChatList" && q.body.after !== "")).toBe(false);
});

it("does not erase edits made while reconciling a previous send", async () => {
  mount(q => {
    if (q.operation === "BotChatSend") return Promise.resolve({ unconfirmed: true });
    if (q.operation === "Receipt") return Promise.resolve({ data: { phase: "settled", outcome: "succeeded" } });
  });
  const input = await screen.findByLabelText(t.compose);
  fireEvent.change(input, { target: { value: "first" } });
  fireEvent.click(screen.getByRole("button", { name: t.send }));
  const reconcile = await screen.findByRole("button", { name: t.reconcile });
  expect(input).toHaveValue("first");
  fireEvent.change(input, { target: { value: "next" } });
  fireEvent.click(reconcile);
  await screen.findByText(t.receipt + t.state("succeeded"));
  expect(input).toHaveValue("next");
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
