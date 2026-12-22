// @screenshot palette-open
// AC-N-06, AC-N-05 and the overlay rule: menu commands reach the page once; nothing acts on tabs behind a modal layer.
const dockOpen = () => { const el = probe.q(".bottom-dock"); return Boolean(el) && !el.hidden; };
const out = { tabsBefore: probe.tabs().length };
await probe.menu("toggle-panel");
await probe.wait(dockOpen, { timeout: 8000, label: "bottom panel open" });
out.panelOpened = true;
await probe.menu("toggle-panel");
await probe.wait(() => !dockOpen(), { label: "bottom panel closed" });
out.panelClosed = true;
const tabA = probe.qa('.tabstrip [role="tab"]').find((el) => el.getAttribute("aria-label").startsWith("probe thread A"));
probe.click(tabA);
await probe.wait(() => probe.tabs()[1].selected, { label: "tab A" });
await probe.menu("new-tab");
await probe.wait(() => probe.tabs()[0].selected, { label: "new-tab focuses the first tab" });
out.newTab = true;
probe.click(tabA);
await probe.wait(() => probe.tabs()[1].selected, { label: "tab A again" });
await probe.menu("palette");
await probe.wait(() => probe.exists(".palette"), { label: "palette" });
await probe.settle();
await probe.menu("close-tab");
await probe.sleep(250);
out.tabsBehindPalette = probe.tabs().length;
out.pageKeyBehindPalette = probe.key("Meta+9", probe.q(".palette input"));
await probe.sleep(150);
out.selectedBehindPalette = probe.tabs().findIndex((t) => t.selected);
return {
  ...out,
  pass: out.tabsBehindPalette === out.tabsBefore && out.pageKeyBehindPalette === false && out.selectedBehindPalette === 1,
};
