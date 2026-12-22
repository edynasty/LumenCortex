// @screenshot held-at-delivery
// @timeout 60000
// AC-D-12, first half. While the run is held, a pause point "before delivery" is added in the list: Desktop
// sends the run the whole table at once (Core's snapshot has both points, the read_file one still off) and
// the list shows no mismatch. "继续" then runs past the switched-off read_file point and Core holds the run
// before delivery, by the new point.
const api = probe.api;
const { session } = JSON.parse(localStorage.getItem("lcx-probe-m4d1"));
const detail = () => probe.q('.timeline section.tl-detail[aria-label="详情"]');
const points = () => detail().querySelector("details.dbg-points");
const select = points().querySelector(".dbg-point-add select");
Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(select, "BeforeDelivery");
select.dispatchEvent(new Event("change", { bubbles: true }));
await probe.wait(() => !points().querySelector(".dbg-point-add input"), { label: "tool field gone for a non-tool boundary" });
probe.click([...points().querySelectorAll("button")].find((el) => el.textContent.trim() === "添加"));
const row = () => [...points().querySelectorAll(".dbg-check")].find((el) => el.textContent === "每次交付之前");
await probe.wait(() => row()?.querySelector("input").checked, { label: "point listed" });
await probe.wait(async () => (await api.GetAgentDebugSnapshot(session)).breakpoints?.length === 2, { timeout: 5000, label: "Core has the whole table" });
const table = (await api.GetAgentDebugSnapshot(session)).breakpoints;
await probe.wait(() => !probe.exists(".timeline .dbg-points-differ"), { timeout: 5000, label: "no mismatch shown" });

const hubAgent = async () => (await api.GetHubView(session)).agents.find((a) => a.sessionId === session);
const bar = () => detail()?.querySelector('[role="group"][aria-label="Agent 停住的位置"]');
await probe.wait(() => [...(bar()?.querySelectorAll("button") ?? [])].some((el) => el.textContent.trim() === "继续" && !el.disabled), { timeout: 5000, label: "Continue enabled" });
probe.click([...bar().querySelectorAll("button")].find((el) => el.textContent.trim() === "继续"));
await probe.wait(async () => { const a = await hubAgent(); return a?.state === "paused" && a.boundary?.event === "BeforeDelivery"; }, { timeout: 20000, label: "Core holds the run before delivery" });
const agent = await hubAgent();
await probe.wait(() => bar()?.querySelector(".dbg-bar-where")?.textContent.startsWith("停在 交付之前"), { timeout: 5000, label: "bar follows" });
await probe.settle();
const delivery = table.find((p) => p.event === "BeforeDelivery");
const read = table.find((p) => p.event === "BeforeToolCall");
const events = (await api.ResumeRuntimeEvents({ sessionId: session, after: 0, limit: 500 })).events;
return {
  table, boundary: agent.boundary, reason: agent.paused?.reason,
  where: bar().querySelector(".dbg-bar-where").textContent, why: bar().querySelector(".dbg-bar-why").textContent,
  toolEnds: events.filter((e) => e.type === "tool.end").length,
  pass: delivery?.enabled === true && read?.enabled === false && read?.tool === "read_file"
    && agent.paused?.reason === delivery.id && bar().querySelector(".dbg-bar-why").textContent === "原因：暂停点“每次交付之前”"
    && events.filter((e) => e.type === "tool.end").length === 4,
};
