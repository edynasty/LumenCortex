// @screenshot zh-dark-820
await probe.resize(820, 760);
await probe.settle();
const overflow = document.documentElement.scrollWidth > document.documentElement.clientWidth;
const strip = probe.rect(".tabstrip");
const toolbar = probe.rect(".lc-window > .toolbar");
return { inner: [innerWidth, innerHeight], strip, toolbar, sidebarSlot: probe.rect(".sidebar-slot"), overflow, pass: !overflow && innerWidth === 820 && toolbar.height <= 60 && strip.height <= 34 && probe.q(".lc-window > .toolbar .tabstrip") !== null };
