// @timeout 30000
// The IDE opens with the Agent panel docked beside the editors, on a new conversation. A task sent from
// the panel's composer ("[slow]": the fake model streams 40 parts over ~10 s) becomes a Core session and
// the panel's own tab, with the running ring, and the window stays in the IDE. Then a real ⌃⌘1 while
// the run streams.
const front = (mode) => {
  const views = probe.qa(`.mode-stack > [data-mode-view="${mode}"]`);
  return views.length === 2 && views.every((el) => !el.classList.contains("is-away"));
};
await probe.wait(() => front("ide"), { timeout: 5000, label: "IDE in front" });
await probe.wait(() => probe.exists(".inspector-slot .agent-panel .new-thread textarea"), { timeout: 10000, label: "panel on a new conversation" });
const text = "[slow] M3 panel run";
probe.type(".agent-panel .new-thread textarea", text);
await probe.wait(() => !probe.q(".agent-panel .send-btn").disabled, { label: "send enabled" });
probe.click(".agent-panel .send-btn");
const session = await probe.wait(async () => (await probe.api.GetState()).sessions.find((s) => s.goal.startsWith(text)), { timeout: 10000, label: "session" });
await probe.wait(async () => (await probe.api.GetState()).activeRuns.some((r) => r.sessionId === session.id), { timeout: 10000, label: "run active" });
const selected = () => probe.q('.agent-panel [role="tab"][aria-selected="true"]');
await probe.wait(() => selected()?.textContent.includes(text), { timeout: 5000, label: "the panel's tab for the run" });
await probe.wait(() => selected()?.querySelector(".lumen-indicator"), { timeout: 5000, label: "running ring on the tab" });
window.__m3 = { session: session.id, text };
const mode = probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode;
return {
  session: session.id, mode, tab: selected()?.textContent.trim(),
  tabs: probe.qa('.agent-panel [role="tab"]').map((el) => el.textContent.trim()),
  native: [{ action: "key", key: "1", modifiers: ["ctrl", "cmd"] }],
  pass: mode === "ide",
};
