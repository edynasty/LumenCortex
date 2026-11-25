// @screenshot r3-zh-dark-1440
// RC-CHG-01: a 40px title row, every control 28px tall on its centre line, the rail's buttons 36px, Back
// over the main pane while the sidebar is docked with the tabs right after Forward (LC-D02; the lead
// holds only the sidebar toggle and the workspace switch), and a drag zone right of the tabs.
await probe.resize(1440, 900);
await probe.settle();
const row = probe.titleRow();
const rail = probe.rect(".rail-btn");
const tab = probe.q('[role="tab"]').getBoundingClientRect();
const nav = probe.q(".toolbar-nav").getBoundingClientRect();
const pane = probe.q(".main-pane").getBoundingClientRect();
const info = await probe.api.ProbeInfo();
return {
  row, rail, navLeft: nav.left, tabLeft: tab.left, paneLeft: pane.left, titlebarStyle: info.titlebarStyle, inner: [innerWidth, innerHeight],
  native: [{ action: "bounds" }],
  pass: row.height === 40 && row.maxCentreOffset <= 0.5 && row.controlHeights.length === 1 && row.controlHeights[0] === 28
    && rail.width === 36 && rail.height === 36 && Math.abs(nav.left - pane.left) <= 1 && tab.left - nav.right >= 0 && tab.left - nav.right <= 8
    && row.drag.length >= 96 && info.titlebarStyle === 1,
};
