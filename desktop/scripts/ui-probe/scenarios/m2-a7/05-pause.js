// @screenshot timeline-paused
// @timeout 60000
// A second task whose first reply streams for ~10 s before its tool call ("[slow] [tool]"), opened on its
// Timeline view while it runs. The agent's Pause, pressed in the view's agent detail, is a Hub command:
// Core stops the run at its next boundary, the Hub view says "paused", the detail's state word follows
// ("已暂停") and "继续" appears in the pause bar (D4-1, module-4-debug DESIGN §2.1: a held run's controls
// move there, Pause leaves the action row), the list gains Core's agent.paused event, and no model
// request is made while it stays paused.
const api = probe.api;
probe.click(probe.qa('[role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer" });
probe.type(".new-thread textarea", "[slow] [tool] probe pause");
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
const session = await probe.wait(async () => (await api.GetState()).sessions.find((s) => s.goal.startsWith("[slow] [tool] probe pause")), { timeout: 10000, label: "session" });
const ids = JSON.parse(localStorage.getItem("lcx-probe-m2a7"));
localStorage.setItem("lcx-probe-m2a7", JSON.stringify({ ...ids, pause: session.id }));
await probe.wait(() => probe.tabs().some((t) => t.selected && t.title.startsWith("[slow] [tool] probe pause")), { timeout: 10000, label: "thread in front" });
probe.click(probe.q('[role="radio"][aria-label="时间线"]'));

const detail = () => probe.q('.timeline section.tl-detail[aria-label="详情"]');
const button = (name) => [...(detail()?.querySelectorAll(".tl-actions button") ?? [])].find((el) => el.textContent.trim() === name);
const barButton = (name) => [...(detail()?.querySelectorAll('[role="group"][aria-label="Agent 停住的位置"] button') ?? [])].find((el) => el.textContent.trim() === name);
await probe.wait(() => button("暂停") && !button("暂停").disabled, { timeout: 10000, label: "Pause enabled (agent live)" });
const before = (await api.ResumeRuntimeEvents({ sessionId: session.id, after: 0, limit: 200 })).events.filter((e) => e.type === "llm.request").length;
probe.click(button("暂停"));

const hubAgent = async () => (await api.GetHubView(session.id)).agents.find((a) => a.sessionId === session.id);
await probe.wait(async () => (await hubAgent())?.state === "paused", { timeout: 20000, label: "Core says paused" });
await probe.wait(() => detail().querySelector(".tl-state-word")?.textContent === "已暂停" && barButton("继续") && !barButton("继续").disabled && !button("暂停"), { timeout: 5000, label: "detail follows" });
await probe.wait(() => probe.qa(".timeline .tl-row .tl-title").some((el) => el.textContent === "已暂停"), { timeout: 5000, label: "agent.paused row" });
const agent = await hubAgent();
const pausedAt = (await api.ResumeRuntimeEvents({ sessionId: session.id, after: 0, limit: 200 })).events.filter((e) => e.type === "llm.request").length;
await probe.sleep(2500);
const stillPaused = (await hubAgent())?.state === "paused";
const after = (await api.ResumeRuntimeEvents({ sessionId: session.id, after: 0, limit: 200 })).events.filter((e) => e.type === "llm.request").length;
const running = (await api.GetState()).activeRuns.some((r) => r.sessionId === session.id);
await probe.settle();
return {
  boundary: agent?.boundary, requests: { before, pausedAt, after }, stillPaused, running,
  pass: stillPaused && running && after === pausedAt && Boolean(agent?.boundary?.event),
};
