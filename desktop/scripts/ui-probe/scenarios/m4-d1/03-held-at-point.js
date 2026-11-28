// @screenshot held-at-point
// @timeout 60000
// AC-D-01. A follow-up "[tool]" sent from the conversation: the run Desktop starts carries the saved
// point (Core's debug table for the run has it), stops before the read_file call, and stays there: no
// tool.end for 2 s. The Timeline's pause bar says where ("停在 工具调用之前 · read_file · 第 n 步") and
// why (the saved point, by its words), with Continue and the split "下一个边界" / "单步到".
const api = probe.api;
const { session } = JSON.parse(localStorage.getItem("lcx-probe-m4d1"));
const events = async () => (await api.ResumeRuntimeEvents({ sessionId: session, after: 0, limit: 500 })).events;
const count = (list, type) => list.filter((e) => e.type === type).length;
const toolEndsBefore = count(await events(), "tool.end");

probe.click(probe.q('[role="radio"][aria-label="对话"]'));
await probe.wait(() => probe.exists(".composer-dock textarea"), { label: "thread composer" });
probe.type(".composer-dock textarea", "[tool] probe debug held");
await probe.wait(() => !probe.q(".composer-dock .send-btn").disabled, { label: "send enabled" });
probe.click(".composer-dock .send-btn");

const hubAgent = async () => (await api.GetHubView(session)).agents.find((a) => a.sessionId === session);
await probe.wait(async () => { const a = await hubAgent(); return a?.live && a.state === "paused" && a.boundary?.event === "BeforeToolCall"; }, { timeout: 20000, label: "Core holds the run before the tool call" });
const agent = await hubAgent();
const snapshot = await api.GetAgentDebugSnapshot(session);

probe.click(probe.q('[role="radio"][aria-label="时间线"]'));
const bar = () => probe.q('.timeline section.tl-detail [role="group"][aria-label="Agent 停住的位置"]');
await probe.wait(() => bar()?.querySelector(".dbg-bar-why"), { timeout: 10000, label: "pause bar" });
await probe.settle();
const where = bar().querySelector(".dbg-bar-where").textContent;
const why = bar().querySelector(".dbg-bar-why").textContent;
const buttons = [...bar().querySelectorAll("button")].map((el) => ({ text: el.textContent.trim(), label: el.getAttribute("aria-label"), disabled: el.disabled }));
const differ = probe.exists(".timeline .dbg-points-differ");

await probe.sleep(2000);
const later = await events();
const still = await hubAgent();
return {
  boundary: agent.boundary, reason: agent.paused?.reason, table: snapshot.breakpoints, where, why, buttons, differ,
  toolEnds: { before: toolEndsBefore, after: count(later, "tool.end") },
  pass: snapshot.breakpoints?.length === 1 && snapshot.breakpoints[0].event === "BeforeToolCall" && snapshot.breakpoints[0].tool === "read_file"
    && agent.paused?.reason === snapshot.breakpoints[0].id
    && where === `停在 工具调用之前 · read_file · 第 ${agent.boundary.step} 步`
    && why === "原因：暂停点“每次工具调用之前 · 仅 read_file”"
    && buttons.length === 3 && buttons[0].text === "继续" && buttons[1].text === "下一个边界" && buttons[2].label === "单步到" && buttons.every((b) => !b.disabled)
    && !differ && count(later, "tool.end") === toolEndsBefore && still.state === "paused",
};
