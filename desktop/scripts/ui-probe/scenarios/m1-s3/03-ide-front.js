// @screenshot s3-ide-dark-1440
// The real ⌃⌘2 went through the View menu: the IDE is in front in both stacks and the switch says so,
// the Agents workspace is behind (inert), the slow run is still streaming, and the explorer lists the
// fixture checkout. The title row keeps R3's geometry with drag zones beside the command center.
// From here on every change to the Agents segment is logged: Focus Pulse must arrive once and then stay
// still. Then a real press and drag in the title row's drag zone.
const [key] = __NATIVE__;
// The sidebar's and the main content's stacks; the right-hand column has views of its own (InspectorFrame).
const front = (mode) => {
  const views = probe.qa(`.mode-stack > [data-mode-view="${mode}"]`);
  return views.length === 2 && views.every((el) => !el.classList.contains("is-away"));
};
await probe.wait(() => front("ide"), { timeout: 5000, label: "IDE in front" });
await probe.wait(() => probe.exists('.ide-tree [role="treeitem"]'), { timeout: 10000, label: "explorer lists the checkout" });
await probe.resize(1440, 900);
await probe.settle();
const agentsSegment = probe.q('.mode-switch [role="radio"][data-mode="agents"]');
const pulseLog = [];
const record = () => pulseLog.push({
  at: Math.round(performance.now()), label: agentsSegment.getAttribute("aria-label"),
  badge: agentsSegment.querySelector(".mode-pulse")?.className ?? null,
});
record();
new MutationObserver(record).observe(agentsSegment, { attributes: true, childList: true, subtree: true });
window.__s3.pulseLog = pulseLog;
const agentsAway = probe.qa('[data-mode-view="agents"]').every((el) => el.classList.contains("is-away") && el.hasAttribute("inert"));
const checked = probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode;
const slowRunning = (await probe.api.GetState()).activeRuns.some((r) => r.sessionId === window.__s3.slow);
const files = probe.qa('.ide-tree [role="treeitem"]').map((el) => el.getAttribute("title"));
const centre = probe.text(".command-center");
const row = probe.titleRow();
return {
  key, checked, agentsAway, slowRunning, files, centre, row, spoken: window.__s3.spoken.slice(),
  // The vertical part stays small: a 900pt window nearly fills a 1080p display's visible frame and macOS
  // holds a dragged window's edge at the Dock, so a larger one measures the screen, not the app (a first
  // run on 2026-11-25 moved 59 of 80).
  native: [{ action: "click", x: row.drag.x, y: row.drag.y }, { action: "drag", x: row.drag.x, y: row.drag.y, dx: -140, dy: 20 }],
  pass: checked === "ide" && agentsAway && slowRunning && files.includes("README.md") && files.includes("scratch.txt")
    && row.height === 40 && row.maxCentreOffset <= 0.5 && row.controlHeights.length === 1 && row.controlHeights[0] === 28 && row.drag.length >= 96
    && /IDE/.test(window.__s3.spoken[0] ?? ""),
};
