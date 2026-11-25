// @screenshot s3-agents-back-dark-1440
// @timeout 40000
// ⌃⌘1 brought the Agents workspace back as it was left: the same tabs, the unsent draft, the keyboard in
// the composer (the terminal it left from is in the IDE's panel, which the Agents workspace keeps
// closed). The terminal is the same one, never restarted, its output intact. The slow run finished on its
// own with the whole reply; the failed run is in "needs attention", so the pulse left the switch (it shows
// only on the segment not in front). Then the IDE comes forward again with a real ⌃⌘2.
const [key] = __NATIVE__;
// The sidebar's and the main content's stacks; the right-hand column has views of its own (InspectorFrame).
const front = (mode) => {
  const views = probe.qa(`.mode-stack > [data-mode-view="${mode}"]`);
  return views.length === 2 && views.every((el) => !el.classList.contains("is-away"));
};
await probe.wait(() => front("agents"), { timeout: 5000, label: "Agents in front" });
await probe.settle();
const composer = probe.q(".new-thread textarea");
const draft = composer?.value;
const focusInComposer = document.activeElement === composer;
const tabs = probe.qa('.lc-window > .toolbar [role="tab"]').map((el) => el.id);
const terminal = probe.q(".xterm");
const sameTerminal = terminal?.dataset.probe === "s3-shell" && probe.qa(".xterm-rows > div").some((row) => row.textContent.trim() === "s3-42");
await probe.wait(async () => !(await probe.api.GetState()).activeRuns.some((r) => r.sessionId === window.__s3.slow), { timeout: 30000, label: "slow run finished" });
const slow = await probe.api.GetSession(window.__s3.slow);
const failing = await probe.api.GetSession(window.__s3.failing);
const pulseOnSwitch = probe.qa(".mode-switch .mode-pulse").length;
const attention = probe.qa(".thread-row").filter((el) => (el.getAttribute("aria-label") || "").startsWith("[fail] S3 pulse source")).length;
return {
  key, draft, focusInComposer, tabs, tabsBefore: window.__s3.tabs, sameTerminal, starts: window.__s3.starts,
  slow: slow.status, failing: failing.status, pulseOnSwitch, attention, spoken: window.__s3.spoken.slice(),
  native: [{ action: "key", key: "2", modifiers: ["ctrl", "cmd"] }],
  pass: draft === "S3 draft that survives the switch" && focusInComposer && JSON.stringify(tabs) === JSON.stringify(window.__s3.tabs)
    && sameTerminal && window.__s3.starts === 1 && slow.status === "completed" && failing.status === "failed" && pulseOnSwitch === 0
    && window.__s3.spoken.some((text) => /Agents/.test(text)),
};
