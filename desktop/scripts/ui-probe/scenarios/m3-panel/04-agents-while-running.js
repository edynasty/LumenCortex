// Agents in front while the panel's run streams: the Agents title row did not gain a tab for it (the
// panel's tabs are its own), and the sidebar lists the conversation. A real ⌃⌘2 goes back to the IDE.
const front = (mode) => {
  const views = probe.qa(`.mode-stack > [data-mode-view="${mode}"]`);
  return views.length === 2 && views.every((el) => !el.classList.contains("is-away"));
};
await probe.wait(() => front("agents"), { timeout: 5000, label: "Agents in front" });
const titles = probe.qa('.lc-window > .toolbar [role="tab"]').map((el) => el.textContent.trim());
const row = probe.qa(".thread-row").some((el) => (el.getAttribute("aria-label") || "").startsWith(window.__m3.text));
const running = (await probe.api.GetState()).activeRuns.some((r) => r.sessionId === window.__m3.session);
return {
  titles, row, running,
  native: [{ action: "key", key: "2", modifiers: ["ctrl", "cmd"] }],
  pass: !titles.some((title) => title.includes(window.__m3.text)) && row,
};
