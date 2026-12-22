// @screenshot timeline-run
// @timeout 60000
// A task the fake model answers with one read_file call ("[tool]"), run to its end by Core. Opened on its
// Timeline view (the page bar's segment, a step of the tab's history): one run group, ended, which also
// holds the turn's session.start (Core sends it before the run has an id); the model requests and replies
// of both steps; the tool as one row, its start and end paired, with a duration and "成功"; every event
// Core sent has words, none is shown by its type name. The rows are checked against Core's own history,
// whose stored tool.start has the name and step but not the arguments (DESIGN §14.4).
const api = probe.api;
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
probe.click(probe.qa('[role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer" });
probe.type(".new-thread textarea", "[tool] probe timeline");
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
const session = await probe.wait(async () => (await api.GetState()).sessions.find((s) => s.goal.startsWith("[tool] probe timeline")), { timeout: 10000, label: "session" });
localStorage.setItem("lcx-probe-m2a7", JSON.stringify({ tool: session.id }));
await probe.wait(async () => !(await api.GetState()).activeRuns.some((r) => r.sessionId === session.id) && (await api.GetSession(session.id)).status !== "running", { timeout: 30000, label: "run finished" });
const status = (await api.GetSession(session.id)).status;
await probe.wait(() => probe.tabs().some((t) => t.selected && t.title.startsWith("[tool] probe timeline")), { label: "thread in front" });

probe.click(probe.q('[role="radio"][aria-label="时间线"]'));
const toolRow = () => probe.qa(".timeline .tl-row").find((el) => el.querySelector(".tl-title")?.textContent === "read_file");
await probe.wait(() => toolRow() && /成功$/.test(toolRow().querySelector(".tl-end")?.textContent ?? ""), { timeout: 10000, label: "paired tool row" });
await probe.settle();

const rows = probe.qa(".timeline .tl-row").map((el) => ({
  title: el.querySelector(".tl-title")?.textContent ?? "",
  detail: el.querySelector(".tl-row-detail")?.textContent ?? "",
  end: el.querySelector(".tl-end")?.textContent ?? "",
}));
const groups = probe.qa(".timeline .tl-group-head").map((el) => el.textContent);
const layout = probe.q(".timeline").dataset.layout;
const history = await api.ResumeRuntimeEvents({ sessionId: session.id, after: 0, limit: 200 });
const types = history.events.map((event) => event.type);
const tools = rows.filter((row) => row.title === "read_file");
const requests = rows.filter((row) => row.title.startsWith("模型请求"));
const replies = rows.filter((row) => row.title.startsWith("模型回复"));
const count = (type) => types.filter((t) => t === type).length;
const raw = rows.filter((row) => /^[a-z_]+\.[a-z_.]+$/.test(row.title));
return {
  status, layout, groups, rows, types, toolStart: history.events.find((event) => event.type === "tool.start")?.data,
  pass: status === "completed" && layout === "wide"
    && groups.length === 1 && groups[0].includes("已结束") && !groups[0].includes("出错")
    && rows[0]?.title === "本轮开始"
    && tools.length === 1 && tools[0].detail === "第 1 步" && /^\d+(\.\d)? (毫秒|秒) · 成功$/.test(tools[0].end)
    && count("tool.start") === 1 && count("tool.end") === 1
    && requests.length === count("llm.request") && requests.length >= 2 && replies.length === count("llm.complete")
    && rows.some((row) => row.title === "运行开始") && rows.some((row) => row.title === "运行结束")
    && raw.length === 0 && rows.length === types.length - 1,
};
