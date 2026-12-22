// @screenshot stale
// @timeout 30000
// AC-D-03. The scenario sends Core a debug command straight through the bridge (the run's own table
// again, at the current revision): Core takes it and moves the revision on. In the same tick "继续" is
// pressed in the bar, still carrying the old revision: Core refuses it as stale, the run stays held, and
// the detail says the state changed and re-reads.
const api = probe.api;
const { session } = JSON.parse(localStorage.getItem("lcx-probe-m4d1"));
const hubAgent = async () => (await api.GetHubView(session)).agents.find((a) => a.sessionId === session);
const detail = () => probe.q('.timeline section.tl-detail[aria-label="详情"]');
const bar = () => detail()?.querySelector('[role="group"][aria-label="Agent 停住的位置"]');
const continueButton = () => [...(bar()?.querySelectorAll("button") ?? [])].find((el) => el.textContent.trim() === "继续");
const shownRevision = (await hubAgent()).revision;
const snapshot = await api.GetAgentDebugSnapshot(session);
const moved = await api.ControlAgentDebug({ sessionId: session, runId: snapshot.runId, revision: snapshot.revision, action: "breakpoints", breakpoints: snapshot.breakpoints });
probe.click(continueButton());

const stale = "命令已过期：Agent 状态已经变化，已重新读取，请再试一次。";
await probe.wait(() => detail()?.textContent.includes(stale), { timeout: 8000, label: "stale said" });
await probe.wait(() => continueButton() && !continueButton().disabled, { timeout: 8000, label: "Continue enabled again" });
await probe.sleep(1000);
const after = await hubAgent();
await probe.settle();
return {
  revisions: { shown: shownRevision, before: snapshot.revision, moved: moved.revision, now: after.revision }, state: after.state, boundary: after.boundary?.event,
  pass: shownRevision === snapshot.revision && moved.revision > snapshot.revision && after.revision === moved.revision
    && after.state === "paused" && after.boundary?.event === "AfterToolCall",
};
