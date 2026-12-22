// @screenshot r3-zh-dark-560
// At 560 (sidebar and rail in a drawer) the title row keeps its 40px geometry and a drag zone of at
// least 48px. Bounds first, then a real drag from that zone.
await probe.resize(560, 760);
await probe.settle();
const row = probe.titleRow();
const overflow = document.documentElement.scrollWidth > document.documentElement.clientWidth;
return {
  row, overflow, inner: [innerWidth, innerHeight],
  native: [{ action: "bounds" }],
  pass: !overflow && innerWidth === 560 && row.height === 40 && row.maxCentreOffset <= 0.5 && row.drag.length >= 48,
};
