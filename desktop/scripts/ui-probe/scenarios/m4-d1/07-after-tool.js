// @screenshot after-tool-step
// @timeout 30000
// AC-D-02, first half. The real click sent the Hub's step with unit "tool": Core ran the read_file call
// and held the run after it. The bar follows: "停在 工具调用之后 · read_file", reason "单步：到工具结束后";
// the menu is closed.
const [activate, click] = __NATIVE__;
const api = probe.api;
const { session } = JSON.parse(localStorage.getItem("lcx-probe-m4d1"));
const hubAgent = async () => (await api.GetHubView(session)).agents.find((a) => a.sessionId === session);
await probe.wait(async () => { const a = await hubAgent(); return a?.state === "paused" && a.boundary?.event === "AfterToolCall"; }, { timeout: 15000, label: "Core holds the run after the tool call" });
const agent = await hubAgent();
const bar = () => probe.q('.timeline section.tl-detail [role="group"][aria-label="Agent 停住的位置"]');
await probe.wait(() => bar()?.querySelector(".dbg-bar-where")?.textContent.startsWith("停在 工具调用之后"), { timeout: 5000, label: "bar follows" });
await probe.settle();
const where = bar().querySelector(".dbg-bar-where").textContent;
const why = bar().querySelector(".dbg-bar-why")?.textContent;
const events = (await api.ResumeRuntimeEvents({ sessionId: session, after: 0, limit: 500 })).events;
return {
  activate, click, boundary: agent.boundary, reason: agent.paused?.reason, where, why, menuOpen: probe.exists('[role="menu"][aria-label="单步到"]'),
  toolEnds: events.filter((e) => e.type === "tool.end").length,
  pass: agent.paused?.reason === "step_tool" && where.startsWith("停在 工具调用之后 · read_file") && why === "原因：单步：到工具结束后"
    && !probe.exists('[role="menu"][aria-label="单步到"]') && events.filter((e) => e.type === "tool.end").length === 2,
};
