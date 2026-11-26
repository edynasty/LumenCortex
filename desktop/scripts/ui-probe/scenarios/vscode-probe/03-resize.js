// V2: resizing a host must relayout its part. Sidebar 264 -> 200, panel 208 -> 300, then back.
const before = await window.__lcProbe.measureHosts();
const sidebarNarrow = await window.__lcProbe.resizeHost("sidebar", { width: 200 });
const panelTall = await window.__lcProbe.resizeHost("panel", { height: 300 });
await probe.settle();
const after = await window.__lcProbe.measureHosts();
await window.__lcProbe.resizeHost("sidebar", { width: 264 });
await window.__lcProbe.resizeHost("panel", { height: 208 });
return { before, sidebarNarrow, panelTall, after };
