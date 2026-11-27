// @screenshot no-blur
// Same open palette as step 05's snapshot, with the glass layer's backdrop-filter switched off.
const panel = probe.q(".palette");
const read = () => { const s = getComputedStyle(panel, "::before"); return s.webkitBackdropFilter || s.backdropFilter; };
const before = read();
const style = document.createElement("style");
style.textContent = ".palette::before { backdrop-filter: none !important; -webkit-backdrop-filter: none !important; }";
document.head.append(style);
await probe.settle();
const after = read();
return { before, after, pass: before !== "none" && after === "none" };
