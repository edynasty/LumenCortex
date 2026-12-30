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

function mount(overrides: (q: MuseRequest) => Promise<MuseResponse> | undefined) {
  const connect = vi.spyOn(bridge, "museAccess").mockResolvedValue(access);
  const call = vi.spyOn(bridge, "museCall").mockImplementation(async q => {
    const custom = overrides(q);
    if (custom) return custom;
    switch (q.operation) {
      case "BotList": return { data: { bots: [bot] } };
      case "CardList": return { data: { cards: [card] } };
      case "BotMemoryGet": return { data: { digest: "v1", content: "private text" } };
      case "BotBindingList": return { data: { bindings: [] } };
      case "Workspaces": return { data: [] };
      default: return { code: "NOT_SUPPORTED" };
    }
  });
  render(<MuseView />);
  return { call, connect };
}

afterEach(() => { vi.restoreAllMocks(); sessionStorage.clear(); });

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
