// @screenshot r3-zh-light-1440-collapsed
// With the sidebar collapsed Back and Forward follow the lead (sidebar toggle, workspace switch) and the
// tabs follow them.
probe.click(probe.q('.toolbar-lead button[aria-keyshortcuts^="Meta+B"]'));
await probe.wait(() => probe.q(".lc-window").classList.contains("no-sidebar"), { label: "sidebar collapsed" });
await probe.settle();
const row = probe.titleRow();
const tab = probe.q('[role="tab"]').getBoundingClientRect();
const nav = probe.q(".toolbar-nav").getBoundingClientRect();
return {
  row, gap: tab.left - nav.right,
  pass: row.height === 40 && row.maxCentreOffset <= 0.5 && tab.left - nav.right >= 0 && tab.left - nav.right <= 8 && row.drag.length >= 96,
};
