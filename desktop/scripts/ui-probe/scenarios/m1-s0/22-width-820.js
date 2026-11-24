// @screenshot zh-dark-820
await probe.resize(820, 760);
await probe.settle();
const overflow = document.documentElement.scrollWidth > document.documentElement.clientWidth;
const strip = probe.rect(".tabstrip");
return { inner: [innerWidth, innerHeight], strip, sidebarSlot: probe.rect(".sidebar-slot"), overflow, pass: !overflow && innerWidth === 820 && strip.height === 34 };
