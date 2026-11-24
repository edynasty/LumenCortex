// @screenshot reopened-after-run
// @timeout 60000
// AC-T-07: closing the tab of a running thread does not stop it; reopening shows everything it produced.
probe.click(probe.qa('[role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer" });
probe.type(".new-thread textarea", "[slow] probe long run");
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
await probe.wait(() => probe.tabs().some((t) => t.title.startsWith("[slow] probe long run")), { timeout: 10000, label: "run tab" });
const session = await probe.wait(async () => (await probe.api.GetState()).sessions.find((s) => s.goal.startsWith("[slow] probe long run")), { label: "session" });
await probe.wait(async () => (await probe.api.GetState()).activeRuns.some((r) => r.sessionId === session.id), { timeout: 10000, label: "run active" });
const tab = probe.qa('[role="tab"]').find((el) => el.getAttribute("aria-label").startsWith("[slow] probe long run"));
const runningMark = Boolean(tab.querySelector(".lumen-indicator"));
probe.click(tab.querySelector(".tab-close"));
await probe.wait(() => !probe.tabs().some((t) => t.title.startsWith("[slow] probe long run")), { label: "tab closed" });
const dialogs = probe.qa('[role="dialog"]').filter((el) => !el.closest("[hidden]")).length;
await probe.sleep(1500);
const stillRunning = (await probe.api.GetState()).activeRuns.some((r) => r.sessionId === session.id);
const row = () => probe.qa(".thread-row").find((el) => (el.getAttribute("aria-label") || "").startsWith("[slow] probe long run"));
const rowWhileRunning = row()?.getAttribute("aria-label");
await probe.wait(async () => !(await probe.api.GetState()).activeRuns.some((r) => r.sessionId === session.id), { timeout: 40000, label: "run finished on its own" });
const finished = (await probe.api.GetSession(session.id)).status;
probe.click(row());
await probe.wait(() => probe.tabs().find((t) => t.selected)?.title.startsWith("[slow] probe long run"), { label: "tab reopened" });
await probe.wait(() => (probe.text(".msg-assistant") || "").includes("part 39"), { timeout: 15000, label: "the whole reply" });
await probe.settle();
return {
  runningMark, dialogs, stillRunning, rowWhileRunning, finished, replyTail: (probe.text(".msg-assistant") || "").slice(-24),
  pass: runningMark && dialogs === 0 && stillRunning && finished === "completed",
};
