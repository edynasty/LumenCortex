// @screenshot pause-next
// @timeout 60000
// AC-D-11, second half. "下一轮开始时暂停" switched on; the next follow-up's run stops at its first
// boundary with reason "按请求暂停" (Core's pauseOnStart is a pause request made in advance), and the
// switch has turned itself off.
const api = probe.api;
const { session } = JSON.parse(localStorage.getItem("lcx-probe-m4d1"));
probe.click(probe.q('[role="radio"][aria-label="时间线"]'));
const next = () => probe.q(".timeline section.tl-detail .dbg-next input");
await probe.wait(() => next(), { timeout: 10000, label: "pause-next switch" });
probe.click(next());
await probe.wait(() => next().checked, { label: "switch on" });
const savedOn = JSON.parse(localStorage.getItem("lcx-agent-debug") || "{}")[session]?.pauseNext;
const seen = (await api.ResumeRuntimeEvents({ sessionId: session, after: 0, limit: 500 })).events.length;

probe.click(probe.q('[role="radio"][aria-label="对话"]'));
await probe.wait(() => probe.exists(".composer-dock textarea"), { label: "thread composer" });
probe.type(".composer-dock textarea", "[tool] probe debug next");
await probe.wait(() => !probe.q(".composer-dock .send-btn").disabled, { label: "send enabled" });
probe.click(".composer-dock .send-btn");
const hubAgent = async () => (await api.GetHubView(session)).agents.find((a) => a.sessionId === session);
await probe.wait(async () => { const a = await hubAgent(); return a?.live && a.state === "paused"; }, { timeout: 20000, label: "Core holds the run at its first boundary" });
const agent = await hubAgent();
const events = (await api.ResumeRuntimeEvents({ sessionId: session, after: 0, limit: 500 })).events;
const thisRun = events.slice(seen);

probe.click(probe.q('[role="radio"][aria-label="时间线"]'));
const bar = () => probe.q('.timeline section.tl-detail [role="group"][aria-label="Agent 停住的位置"]');
await probe.wait(() => bar()?.querySelector(".dbg-bar-why"), { timeout: 10000, label: "pause bar" });
await probe.settle();
const savedAfter = JSON.parse(localStorage.getItem("lcx-agent-debug") || "{}")[session]?.pauseNext;
return {
  savedOn, savedAfter, switchChecked: next()?.checked, boundary: agent.boundary, reason: agent.paused?.reason,
  where: bar().querySelector(".dbg-bar-where").textContent, why: bar().querySelector(".dbg-bar-why").textContent,
  runEvents: thisRun.map((e) => e.type),
  pass: savedOn === true && savedAfter === false && next()?.checked === false
    && agent.paused?.reason === "pause" && bar().querySelector(".dbg-bar-why").textContent === "原因：按请求暂停"
    && thisRun.length > 0 && !thisRun.some((e) => e.type === "tool.start" || e.type === "llm.complete"),
};
