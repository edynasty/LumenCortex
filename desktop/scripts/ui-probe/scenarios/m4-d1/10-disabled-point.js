// @timeout 60000
// AC-D-11, first half. The point is switched off in the list (the run has ended: only saved), and another
// "[tool]" follow-up runs to its end without stopping: Core's run carries the point disabled, and a held
// run would never complete.
const api = probe.api;
const { session } = JSON.parse(localStorage.getItem("lcx-probe-m4d1"));
const points = () => probe.q(".timeline section.tl-detail details.dbg-points");
const box = () => [...points().querySelectorAll(".dbg-check")].find((el) => el.textContent === "每次工具调用之前 · 仅 read_file")?.querySelector("input");
await probe.wait(() => box(), { timeout: 5000, label: "point listed" });
probe.click(box());
await probe.wait(() => box().checked === false, { label: "point off" });
const saved = JSON.parse(localStorage.getItem("lcx-agent-debug") || "{}")[session];
const pausedBefore = (await api.ResumeRuntimeEvents({ sessionId: session, after: 0, limit: 500 })).events.filter((e) => e.type === "agent.paused").length;

probe.click(probe.q('[role="radio"][aria-label="对话"]'));
await probe.wait(() => probe.exists(".composer-dock textarea"), { label: "thread composer" });
probe.type(".composer-dock textarea", "[tool] probe debug off");
await probe.wait(() => !probe.q(".composer-dock .send-btn").disabled, { label: "send enabled" });
probe.click(".composer-dock .send-btn");
await probe.wait(async () => (await api.GetState()).activeRuns.some((r) => r.sessionId === session), { timeout: 10000, label: "run started" });
await probe.wait(async () => !(await api.GetState()).activeRuns.some((r) => r.sessionId === session) && (await api.GetSession(session)).status !== "running", { timeout: 30000, label: "run completed without stopping" });
const events = (await api.ResumeRuntimeEvents({ sessionId: session, after: 0, limit: 500 })).events;
const status = (await api.GetSession(session)).status;
return {
  saved: saved?.points, status, paused: { before: pausedBefore, after: events.filter((e) => e.type === "agent.paused").length }, toolEnds: events.filter((e) => e.type === "tool.end").length,
  pass: saved?.points?.[0]?.enabled === false && status === "completed"
    && events.filter((e) => e.type === "agent.paused").length === pausedBefore && events.filter((e) => e.type === "tool.end").length === 3,
};
