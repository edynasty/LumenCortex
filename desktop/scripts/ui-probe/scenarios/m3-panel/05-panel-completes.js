// @screenshot panel-done-dark-1440
// @timeout 40000
// Back in the IDE the panel still shows the run, which finished on its own with the whole reply. From
// here the Core reads a conversation makes are counted; a draft is typed into the panel's composer, which
// keeps the keyboard; then a real ⌃⌘1 starts a round trip with nothing running.
const front = (mode) => {
  const views = probe.qa(`.mode-stack > [data-mode-view="${mode}"]`);
  return views.length === 2 && views.every((el) => !el.classList.contains("is-away"));
};
await probe.wait(() => front("ide"), { timeout: 5000, label: "IDE in front" });
const selected = probe.q('.agent-panel [role="tab"][aria-selected="true"]')?.textContent.trim();
await probe.wait(async () => !(await probe.api.GetState()).activeRuns.some((r) => r.sessionId === window.__m3.session), { timeout: 30000, label: "run finished" });
await probe.wait(() => probe.q(".agent-panel .agent-panel-body")?.textContent.includes("part 39"), { timeout: 5000, label: "the whole reply in the panel" });
const session = await probe.api.GetSession(window.__m3.session);

// What a conversation reads from Core (useSessionRuntimeState, the task layer); probe.api is the same
// object, so the probe calls none of these while counting.
const READS = ["MessagePage", "GetWorkflowSummary", "GetSubagentTree", "GetSessionCheckpoints", "GetSession", "GetTaskState"];
const app = window.go.main.App;
window.__m3.reads = [];
for (const name of READS) {
  const call = app[name];
  app[name] = (...args) => { window.__m3.reads.push(name); return call(...args); };
}
await probe.settle();
await probe.sleep(1500);
const idleReads = [...window.__m3.reads];
window.__m3.reads = [];

probe.type(".agent-panel textarea", "M3 panel draft");
const composer = probe.q(".agent-panel textarea");
window.__m3.panel = probe.rect(".agent-panel");
window.__m3.main = probe.rect(".main-pane");
return {
  selected, status: session.status, idleReads, panel: window.__m3.panel,
  focus: document.activeElement === composer,
  native: [{ action: "key", key: "1", modifiers: ["ctrl", "cmd"] }],
  pass: selected?.includes(window.__m3.text) && session.status === "completed" && document.activeElement === composer,
};
