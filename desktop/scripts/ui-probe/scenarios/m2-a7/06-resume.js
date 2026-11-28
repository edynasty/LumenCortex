// @screenshot timeline-resumed
// @timeout 60000
// Resume, pressed in the detail's pause bar: Core continues the run from where it stopped, it makes its tool call
// and its last request, and ends "completed". The list shows agent.resumed and the paired read_file row
// ended "成功"; the detail's state word leaves "已暂停".
const api = probe.api;
const { pause } = JSON.parse(localStorage.getItem("lcx-probe-m2a7"));
const detail = () => probe.q('.timeline section.tl-detail[aria-label="详情"]');
const button = (name) => [...(detail()?.querySelectorAll('[role="group"][aria-label="Agent 停住的位置"] button') ?? [])].find((el) => el.textContent.trim() === name);
// Live events carry the content Core does not store (the error text); kept for the report only.
const live = [];
window.runtime.EventsOn("runtime:event", (event) => { if (event?.sessionId === pause && /overflow|failed|interrupted/.test(event.type)) live.push({ type: event.type, data: event.data }); });
probe.click(button("继续"));
await probe.wait(async () => !(await api.GetState()).activeRuns.some((r) => r.sessionId === pause), { timeout: 30000, label: "run finished" });
const status = (await api.GetSession(pause)).status;
const titles = () => probe.qa(".timeline .tl-row .tl-title").map((el) => el.textContent);
const toolRow = () => probe.qa(".timeline .tl-row").find((el) => el.querySelector(".tl-title")?.textContent === "read_file");
await probe.wait(() => titles().includes("已继续") && /成功$/.test(toolRow()?.querySelector(".tl-end")?.textContent ?? ""), { timeout: 10000, label: "resumed and tool rows" });
await probe.wait(() => detail().querySelector(".tl-state-word")?.textContent !== "已暂停", { timeout: 10000, label: "state word left paused" });
await probe.settle();
const types = (await api.ResumeRuntimeEvents({ sessionId: pause, after: 0, limit: 200 })).events.map((e) => e.type);
return {
  status, live, word: detail().querySelector(".tl-state-word")?.textContent, titles: titles(),
  pass: status === "completed" && types.includes("agent.paused") && types.includes("agent.resumed")
    && types.filter((t) => t === "tool.end").length === 1 && titles().filter((t) => t === "运行结束").length === 1,
};
