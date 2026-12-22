// @timeout 60000
// A first task ("[tool]": one read_file call) runs to its end, so the session exists. On its Timeline
// view the agent's detail is not live; a pause point "before a tool call, only read_file" is added there.
// With no live run it is only saved on this machine: nothing is sent to Core.
const api = probe.api;
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
probe.click(probe.qa('[role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer" });
probe.type(".new-thread textarea", "[tool] probe debug");
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
const session = await probe.wait(async () => (await api.GetState()).sessions.find((s) => s.goal.startsWith("[tool] probe debug")), { timeout: 10000, label: "session" });
localStorage.setItem("lcx-probe-m4d1", JSON.stringify({ session: session.id }));
await probe.wait(async () => !(await api.GetState()).activeRuns.some((r) => r.sessionId === session.id) && (await api.GetSession(session.id)).status !== "running", { timeout: 30000, label: "first run finished" });
await probe.wait(() => probe.tabs().some((t) => t.selected && t.title.startsWith("[tool] probe debug")), { label: "thread in front" });

probe.click(probe.q('[role="radio"][aria-label="时间线"]'));
const detail = () => probe.q('.timeline section.tl-detail[aria-label="详情"]');
const points = () => detail()?.querySelector("details.dbg-points");
await probe.wait(() => points(), { timeout: 10000, label: "pause points section" });
if (!points().open) probe.click(points().querySelector("summary"));
await probe.wait(() => points().open, { label: "section open" });
const toolInput = [...points().querySelectorAll(".dbg-point-add label")].find((el) => el.textContent.startsWith("工具名"))?.querySelector("input");
probe.type(toolInput, "read_file");
const add = [...points().querySelectorAll("button")].find((el) => el.textContent.trim() === "添加");
probe.click(add);
const box = () => [...points().querySelectorAll(".dbg-check")].find((el) => el.textContent === "每次工具调用之前 · 仅 read_file")?.querySelector("input");
await probe.wait(() => box()?.checked, { label: "point listed" });
const saved = JSON.parse(localStorage.getItem("lcx-agent-debug") || "{}")[session.id];
const hubAgent = (await api.GetHubView(session.id)).agents.find((a) => a.sessionId === session.id);
return {
  status: (await api.GetSession(session.id)).status, saved, live: hubAgent?.live,
  pass: saved?.points?.length === 1 && saved.points[0].event === "BeforeToolCall" && saved.points[0].tool === "read_file" && saved.points[0].enabled === true
    && hubAgent?.live === false,
};
