// @screenshot zh-dark-820
// At 820 the page does not scroll sideways and the tabs stay in the title row, on one line: the strip
// fills the 40px row (R3, RC-CHG-01) and its tabs are 28px controls on the row's centre line.
await probe.resize(820, 760);
await probe.settle();
const overflow = document.documentElement.scrollWidth > document.documentElement.clientWidth;
const strip = probe.rect(".tabstrip");
const toolbar = probe.rect(".lc-window > .toolbar");
const tabTops = [...new Set(probe.qa('.lc-window > .toolbar [role="tab"]').map((tab) => Math.round(tab.getBoundingClientRect().top)))];
return {
  inner: [innerWidth, innerHeight], strip, toolbar, tabTops, sidebarSlot: probe.rect(".sidebar-slot"), overflow,
  pass: !overflow && innerWidth === 820 && toolbar.height === 40 && strip.height === toolbar.height && tabTops.length === 1
    && probe.q(".lc-window > .toolbar .tabstrip") !== null,
};
