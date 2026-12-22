// @timeout 60000
// Two runs from the New thread tab: one that streams for ~10 s ("[slow]") and one the fake model rejects
// after 3 s ("[fail]", a 400 the client does not retry). A draft is left unsent in the New thread
// composer, which keeps the focus; then a real ⌃⌘2 (View > IDE, the native menu's accelerator).
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 15000, label: "tab strip" });
const titleTabs = () => probe.qa('.lc-window > .toolbar [role="tab"]');
const send = async (text) => {
  probe.click(titleTabs()[0]);
  await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer on the first tab" });
  probe.type(".new-thread textarea", text);
  await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
  probe.click(".new-thread .send-btn");
  const session = await probe.wait(async () => (await probe.api.GetState()).sessions.find((s) => s.goal.startsWith(text)), { timeout: 10000, label: `session "${text}"` });
  // Core lists the session before the send resolves and opens its tab (~50 ms apart on Core b21049c).
  await probe.wait(() => titleTabs().some((el) => el.textContent.trim().startsWith(text)), { timeout: 5000, label: `tab "${text}"` });
  return session;
};
const slow = await send("[slow] S3 background run");
await probe.wait(async () => (await probe.api.GetState()).activeRuns.some((r) => r.sessionId === slow.id), { timeout: 10000, label: "slow run active" });
const failing = await send("[fail] S3 pulse source");
probe.click(titleTabs()[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer" });
probe.type(".new-thread textarea", "S3 draft that survives the switch");
// From here on every terminal start is counted: the window has one terminal, started once.
window.__s3 = { slow: slow.id, failing: failing.id, starts: 0, tabs: titleTabs().map((el) => el.id) };
const app = window.go.main.App;
const start = app.TerminalStart;
app.TerminalStart = (...args) => { window.__s3.starts += 1; return start(...args); };
// Every text the mode switch's live region takes from here on: a switch made with the keys is spoken.
const region = probe.q(".lc-window > .toolbar .mode-switch + [role='status']");
window.__s3.spoken = [];
new MutationObserver(() => window.__s3.spoken.push(region.textContent)).observe(region, { childList: true, characterData: true, subtree: true });
return {
  slow: slow.id, failing: failing.id, tabs: window.__s3.tabs,
  focusInComposer: document.activeElement === probe.q(".new-thread textarea"),
  native: [{ action: "key", key: "2", modifiers: ["ctrl", "cmd"] }],
  pass: window.__s3.tabs.length === 3 && document.activeElement === probe.q(".new-thread textarea"),
};
