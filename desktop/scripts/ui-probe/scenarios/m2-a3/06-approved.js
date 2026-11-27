// @screenshot inbox-approved
// @timeout 30000
// The real click approved the gate in Core and started the run: Core's workflow has no pending gate, the
// session runs to its end on the fake model. The row leaves the inbox, the badge and its button go, and
// the inbox says nothing needs you; the focus has not fallen out of it.
const [activate, click] = __NATIVE__;
const { id } = window.__m2a3;
const api = probe.api;
const events = () => window.__events.map((e) => `${e.t} ${e.type} ${e.target ?? ""} d${e.detail ?? ""}${e.prevented ? " PREVENTED" : ""}`);
try {
  await probe.wait(async () => (await api.GetWorkflowSummary(id)).pendingGates.length === 0, { timeout: 5000, label: "gate approved in Core" });
} catch (error) {
  return { activate, click, events: events(), button: probe.q(".pulse-inbox .brief-item .btn")?.textContent, pass: false };
}
await probe.wait(async () => (await api.GetSession(id)).status === "completed", { timeout: 20000, label: "run completed" });
await probe.wait(() => probe.qa(".pulse-inbox .brief-item").length === 0, { timeout: 5000, label: "row left" });
await probe.wait(() => !probe.exists(".mode-pulse"), { timeout: 5000, label: "badge gone" });
await probe.settle();
const session = await api.GetSession(id);
return {
  activate, click, events: events(),
  status: session.status,
  empty: probe.text(".pulse-inbox .popover-empty"),
  focus: document.activeElement?.className ?? null,
  pass: session.status === "completed" && !probe.exists(".mode-pulse-hit")
    && probe.text(".pulse-inbox .popover-empty") === "没有需要你处理的事项"
    && Boolean(document.activeElement?.closest(".pulse-inbox")),
};
