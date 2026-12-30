import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { MuseContext, useMuseController } from "../../app/hooks/useMuse";
import { bridge } from "../../lib/bridge";
import type { MuseAccess, MuseRequest, MuseResponse, NotificationChannelView, NotificationView } from "../../lib/muse-types";
import { NotificationsPanel } from "./NotificationsPanel";
import { museCopy as t } from "./copy";
import { notificationCopy as n } from "./notificationCopy";

const channel: NotificationChannelView = { id: "alerts", kind: "webhook", state: "enabled", revision: 4 };
const failed: NotificationView = { id: "delivery-a", channelId: channel.id, eventId: "event-a", kind: "goal.blocked",
  state: "unavailable", reason: "credential_unavailable", attempts: 2, revision: 7, dueMs: 0 };
const botId = "muse";

function mount(respond: (q: MuseRequest) => MuseResponse | Promise<MuseResponse> | undefined, missing: MuseAccess["missing"] = {}) {
  const access: MuseAccess = { generation: "owner", namespace: "desktop", version: "1.20", missing };
  const connect = vi.fn(async () => {});
  const calls: MuseRequest[] = [];
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  vi.spyOn(bridge, "museCall").mockImplementation(async q => {
    calls.push(q);
    const reply = respond(q);
    if (reply) return reply;
    switch (q.operation) {
      case "NotificationChannels": return { data: { channels: [channel] } };
      case "NotificationList": return { data: { deliveries: [failed] } };
      case "NotificationGet": return { data: failed };
      default: return { code: "NOT_SUPPORTED" };
    }
  });
  function Harness() {
    const m = useMuseController(access, connect);
    return <MuseContext.Provider value={m}>
      {m.error && <p role="alert">{m.error}</p>}
      {m.pending && !m.busy && <button onClick={m.reconcile}>{t.reconcile}</button>}
      <NotificationsPanel botId={botId} />
    </MuseContext.Provider>;
  }
  render(<Harness />);
  return { calls, commands: () => calls.filter(q => q.commandId), confirm };
}

const click = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const change = (name: string, value: string) => fireEvent.change(screen.getByLabelText(name), { target: { value } });
const detail = () => within(screen.getByRole("region", { name: n.detail }));

afterEach(() => { vi.restoreAllMocks(); sessionStorage.clear(); });

it("rejects credentials, tokenized URLs and invalid names before sending a revision-zero webhook; persists only the command address", async () => {
  const response = Promise.withResolvers<MuseResponse>();
  const { calls, commands } = mount(q => q.operation === "NotificationChannelPut" ? response.promise : undefined);
  await screen.findByText(channel.id);
  click(n.newChannel);
  change(n.channelId, "ops");
  change(n.kind, "webhook");
  change(n.env, "LCX_NOTIFY_OPS");
  for (const value of ["http://alerts.example", "https://user:sample@alerts.example", "https://alerts.example/notify?token=sample",
    "https://alerts.example/#key", "https://alerts.example/%61", "https://alerts.example/hooks/TokenizedPath", "https://127.0.0.1"]) {
    change(n.endpoint, value);
    click(n.save);
    expect(screen.getByRole("alert")).toHaveTextContent(n.badEndpoint);
  }
  change(n.endpoint, "https://alerts.example/notify");
  for (const value of ["other", "LCX_NOTIFY_", "LCX_NOTIFY_1ID", "LCX_NOTIFY_OPS=value", `LCX_NOTIFY_${"A".repeat(65)}`]) {
    change(n.env, value);
    click(n.save);
    expect(screen.getByRole("alert")).toHaveTextContent(n.badEnv);
  }
  expect(commands()).toEqual([]);
  expect(JSON.stringify(calls)).not.toContain("sample");
  change(n.env, "LCX_NOTIFY_OPS");
  click(n.save);
  expect(commands()).toHaveLength(1);
  expect(commands()[0].body).toEqual({ botId, channelId: "ops", expectedRevision: 0, kind: "webhook",
    endpoint: "https://alerts.example/notify", secretEnv: "LCX_NOTIFY_OPS" });
  expect(JSON.stringify(sessionStorage)).not.toMatch(/alerts\.example|LCX_NOTIFY|ops/);
  await act(async () => { response.resolve({ data: { botId, id: "ops", revision: 1, state: "enabled" } }); await response.promise; });
  expect(screen.queryByLabelText(n.env)).toBeNull();
});

it("rejects non-public webhook literals before sending a command or recording a receipt", async () => {
  const { calls, commands } = mount(() => undefined);
  fireEvent.click(await screen.findByRole("button", { name: n.edit }));
  change(n.env, "LCX_NOTIFY_ALERTS");
  const input = screen.getByLabelText(n.endpoint);
  const save = screen.getByRole("button", { name: n.save });
  const blockedIPv4 = [
    "0.1.2.3", "10.1.2.3", "100.64.0.0", "100.127.255.255", "127.0.0.1", "168.63.129.16", "169.254.169.254",
    "172.16.0.0", "172.31.255.255", "192.0.0.9", "192.0.2.1", "192.88.99.1", "192.168.1.1",
    "198.18.0.0", "198.19.255.255", "198.51.100.1", "203.0.113.1", "224.0.0.1", "239.255.255.255", "240.0.0.1", "255.255.255.255",
  ];
  for (const host of [
    ...blockedIPv4, ...blockedIPv4.map(ip => `[::ffff:${ip}]`),
    "[::ffff:6440:0]", "[0000:0000:0000:0000:0000:FFFF:A83F:8110]", "[::]", "[::1]", "[64:ff9b::808:808]",
    "[1fff:ffff::1]", "[2001::1]", "[2001:01FF:FFFF:FFFF:FFFF:FFFF:FFFF:FFFF]", "[2001:0DB8::1]", "[2002:808:808::1]",
    "[3fff::1]", "[3fff:fff:ffff::1]", "[4000::1]", "[fc00::1]", "[fe80::1]", "[ff02::1]", "[fe80::1%25en0]",
    "127.1", "2130706433", "010.0.0.1", "8.8.8.008", "8.8.8.8..", "[2001:::1]",
  ]) {
    fireEvent.change(input, { target: { value: `https://${host}:8443/notify` } });
    fireEvent.click(save);
    expect(input, host).toHaveAccessibleDescription(n.badEndpoint);
    expect(input, host).toHaveFocus();
  }
  expect(commands()).toEqual([]);
  expect(calls.some(q => q.operation === "Receipt")).toBe(false);
  expect(sessionStorage.getItem("lcx.muse.pending")).toBeNull();
});

it.each([
  "100.63.255.255", "100.128.0.0", "168.63.129.15", "168.63.129.17", "172.32.0.0", "192.0.1.1", "192.0.3.1",
  "192.88.100.1", "198.17.255.255", "198.20.0.0", "198.51.101.1", "203.0.114.1", "223.255.255.255",
  "[::ffff:8.8.8.8]", "[::FFFF:6480:0]", "[2000::1]", "[2001:200::1]", "[2001:db7::1]", "[2001:db9::1]",
  "[2003::1]", "[3fff:1000::1]", "[3fff:ffff::1]", "100.64.0.1.example",
])("submits public webhook host %s unchanged for Core to check", async host => {
  const { commands } = mount(q => q.operation === "NotificationChannelPut" ? { data: { ...channel, revision: 5 } } : undefined);
  fireEvent.click(await screen.findByRole("button", { name: n.edit }));
  const endpoint = `https://${host}:8443/notify`;
  change(n.endpoint, endpoint);
  change(n.env, "LCX_NOTIFY_ALERTS");
  click(n.save);
  await waitFor(() => expect(screen.queryByLabelText(n.endpoint)).toBeNull());
  expect(commands()).toMatchObject([{ operation: "NotificationChannelPut", body: { endpoint } }]);
});

it("omits both webhook properties when switching to system and never rebases a conflicting edit", async () => {
  let moved = false;
  const { commands } = mount(q => {
    if (q.operation === "NotificationChannelPut") { moved = true; return { code: "PRECONDITION_FAILED" }; }
    if (moved && q.operation === "NotificationChannels") return { data: { channels: [{ ...channel, revision: 5 }] } };
  });
  fireEvent.click(await screen.findByRole("button", { name: n.edit }));
  expect(screen.getByLabelText(n.endpoint)).toHaveValue("");
  change(n.endpoint, "https://alerts.example/notify");
  change(n.env, "LCX_NOTIFY_ALERTS");
  change(n.kind, "system");
  click(n.save);
  await screen.findByText(n.stale);
  expect(screen.getByLabelText(n.kind)).toHaveValue("system");
  expect(screen.getByRole("button", { name: n.save })).toBeDisabled();
  expect(commands()).toHaveLength(1);
  expect(commands()[0].body).toEqual({ botId, channelId: channel.id, kind: "system", expectedRevision: 4 });
});

it("confirms a real test, follows the returned delivery even outside the page, and disables using the selected channel revision", async () => {
  const { confirm, commands, calls } = mount(q => {
    if (q.operation === "NotificationChannels" && !q.body.after) return { data: { channels: [], next: "other" } };
    if (q.operation === "NotificationChannelTest") return { data: { id: "test-id", deliveryId: "test-id", botId, state: "queued", revision: 1 } };
    if (q.operation === "NotificationGet") return { data: { ...failed, id: "test-id", kind: "channel.test", state: "delivery_unknown", reason: "possibly_sent", dueMs: 1900000000000 } };
    if (q.operation === "NotificationChannelDisable") return { data: { id: channel.id, botId, state: "disabled", revision: 5 } };
  });
  const channels = within(screen.getByRole("region", { name: n.channels }));
  fireEvent.click(await channels.findByRole("button", { name: t.next }));
  const send = await channels.findByRole("button", { name: n.test });
  confirm.mockReturnValueOnce(false);
  fireEvent.click(send);
  expect(confirm).toHaveBeenCalledWith(n.testConfirm(channel.id));
  expect(commands()).toEqual([]);
  fireEvent.click(send);
  await screen.findByText(n.queued);
  await detail().findByText(n.state("delivery_unknown"));
  expect(detail().getByText(n.due)).toBeVisible();
  expect(detail().queryByRole("button", { name: n.retry })).toBeNull();
  expect(calls).toContainEqual(expect.objectContaining({ operation: "NotificationGet", body: { botId, deliveryId: "test-id" } }));
  click(n.disable);
  await waitFor(() => expect(commands().map(q => q.operation)).toEqual(["NotificationChannelTest", "NotificationChannelDisable"]));
  for (const q of commands()) expect(q.body).toEqual({ botId, channelId: channel.id, expectedRevision: 4 });
});

it("uses the delivery detail revision, not the list revision, and reconciles an uncertain retry without resending", async () => {
  const { commands, calls } = mount(q => {
    if (q.operation === "NotificationList" && !q.body.after) return { data: { deliveries: [], next: "previous" } };
    if (q.operation === "NotificationGet") return { data: { ...failed, state: "exhausted", attempts: 6, revision: 14 } };
    if (q.operation === "NotificationRetry") return { unconfirmed: true };
    if (q.operation === "Receipt") return { data: { phase: "settled", outcome: "succeeded" } };
  });
  fireEvent.click(await screen.findByRole("button", { name: t.next }));
  fireEvent.click(await screen.findByRole("button", { name: /delivery-a/ }));
  const retry = await screen.findByRole("button", { name: n.retry });
  fireEvent.click(retry); fireEvent.click(retry);
  const reconcile = await screen.findByRole("button", { name: t.reconcile });
  expect(retry).toBeDisabled();
  expect(commands()).toHaveLength(1);
  expect(commands()[0].body).toEqual({ botId, deliveryId: failed.id, expectedRevision: 14 });
  fireEvent.click(reconcile);
  await waitFor(() => expect(screen.queryByRole("button", { name: t.reconcile })).toBeNull());
  expect(calls).toContainEqual({ generation: "owner", operation: "Receipt", body: { namespace: "desktop", id: commands()[0].commandId } });
  expect(commands()).toHaveLength(1);
});

it("honors per-operation missing grants, including the additional channel management requirement", async () => {
  const manage = ["notifications.channels.manage.v1"];
  const { commands } = mount(() => undefined, { NotificationRetry: manage, NotificationChannelTest: manage, NotificationChannelDisable: manage, NotificationChannelPut: manage });
  fireEvent.click(await screen.findByRole("button", { name: /delivery-a/ }));
  await screen.findByRole("button", { name: n.retry });
  for (const name of [n.retry, n.test, n.newChannel, n.edit, n.disable]) expect(screen.getByRole("button", { name })).toBeDisabled();
  expect(commands()).toEqual([]);
});

it("keeps a newer accepted delivery visible when its older detail response would allow a retry", async () => {
  mount(q => q.operation === "NotificationList" ? { data: { deliveries: [
    { ...failed, state: "accepted", reason: "accepted_by_webhook", revision: 10 },
  ] } } : undefined);
  fireEvent.click(await screen.findByRole("button", { name: /delivery-a/ }));
  await detail().findByText(n.state("accepted"));
  expect(detail().queryByRole("button", { name: n.retry })).toBeNull();
});
it("does not retry a seventh attempt or use stale detail after a failed read", async () => {
  const { commands } = mount(q => {
    if (q.operation === "NotificationList") return { data: { deliveries: [failed, { ...failed, id: "delivery-b" }] } };
    if (q.operation === "NotificationGet") return q.body.deliveryId === failed.id ? { data: { ...failed, attempts: 7 } } : { code: "NOT_FOUND" };
  });
  fireEvent.click(await screen.findByRole("button", { name: /delivery-a/ }));
  await detail().findByText(n.exhausted);
  expect(detail().queryByRole("button", { name: n.retry })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: /delivery-b/ }));
  await detail().findByText(t.failure("NOT_FOUND"));
  expect(detail().queryByText(failed.eventId)).toBeNull();
  expect(commands()).toEqual([]);
});
