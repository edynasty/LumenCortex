// @screenshot reopened-after-run
// @timeout 60000
// AC-T-07: closing the tab of a running thread does not stop it; reopening shows everything it produced.
probe.click(probe.qa('.tabstrip [role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer" });
probe.type(".new-thread textarea", "[slow] probe long run");
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
await probe.wait(() => probe.tabs().some((t) => t.title.startsWith("[slow] probe long run")), { timeout: 10000, label: "run tab" });
const session = await probe.wait(async () => (await probe.api.GetState()).sessions.find((s) => s.goal.startsWith("[slow] probe long run")), { label: "session" });
await probe.wait(async () => (await probe.api.GetState()).activeRuns.some((r) => r.sessionId === session.id), { timeout: 10000, label: "run active" });
const tab = probe.qa('.tabstrip [role="tab"]').find((el) => el.getAttribute("aria-label").startsWith("[slow] probe long run"));
const runningMark = Boolean(tab.querySelector(".lumen-indicator"));
// LC-D10: the activity rings on screen (the tab's, the sidebar row's, the thread's own) turn in step in
// WebKit, at one angle, and they move unless the system asks for reduced motion. "One angle" allows 2°:
// the angles are read one ring at a time, and one run of the step read 49° / 50° / 50° and, 150 ms
// later, 95° / 95° / 95°. A ring that is not pinned to the timeline is off by an arbitrary angle.
await probe.wait(() => probe.qa(".lumen-indicator").filter((el) => el.getClientRects().length > 0).length >= 2, { label: "two rings" });
const ringAngles = () => probe.qa(".lumen-indicator").filter((el) => el.getClientRects().length > 0).map((el) => {
  const m = new DOMMatrix(getComputedStyle(el).transform);
  return Math.round((Math.atan2(m.b, m.a) * 180) / Math.PI);
});
const inStep = (angles) => angles.length >= 2 && angles.every((angle) => Math.abs(((angle - angles[0] + 540) % 360) - 180) <= 2);
const rings = ringAngles();
await probe.sleep(150);
const ringsLater = ringAngles();
const reducedMotion = matchMedia("(prefers-reduced-motion: reduce)").matches;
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
  runningMark, rings, ringsLater, reducedMotion, dialogs, stillRunning, rowWhileRunning, finished, replyTail: (probe.text(".msg-assistant") || "").slice(-24),
  pass: runningMark && dialogs === 0 && stillRunning && finished === "completed"
    && inStep(rings) && inStep(ringsLater) && (reducedMotion || rings[0] !== ringsLater[0]),
};
