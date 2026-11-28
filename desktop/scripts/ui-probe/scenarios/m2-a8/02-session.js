// @timeout 60000
// A session from the composer, run to its end by Core. With execution on, Core's host configuration says
// so, Core lists the languages it can run, and the tab's view switch offers the Notebook after the
// conversation, the changes and the timeline (DESIGN §15.1).
const api = probe.api;
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
probe.click(probe.qa('[role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer" });
probe.type(".new-thread textarea", "probe notebook view");
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
const session = await probe.wait(async () => (await api.GetState()).sessions.find((s) => s.goal.startsWith("probe notebook view")), { timeout: 10000, label: "session" });
localStorage.setItem("lcx-probe-m2a8", JSON.stringify({ session: session.id }));
await probe.wait(async () => !(await api.GetState()).activeRuns.some((r) => r.sessionId === session.id) && (await api.GetSession(session.id)).status !== "running", { timeout: 30000, label: "run finished" });
await probe.wait(() => probe.tabs().some((t) => t.selected && t.title.startsWith("probe notebook view")), { label: "thread in front" });
await probe.wait(() => probe.qa('.page-bar [role="radio"]').length === 4, { timeout: 5000, label: "four views" });

const config = await api.GetEvalConfig();
const runtimes = await api.ExecutionRuntimes();
const views = probe.qa('.page-bar [role="radio"]').map((el) => el.getAttribute("aria-label") || el.textContent);
return {
  config, runtimes, views,
  pass: config.enabled === true && views.join("|") === "对话|变更|时间线|Notebook" && runtimes.some((runtime) => runtime.language === "python"),
};
