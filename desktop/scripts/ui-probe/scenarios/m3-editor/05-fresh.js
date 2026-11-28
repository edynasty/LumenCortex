// @timeout 20000
// util.ts's tab comes back: the editor shows the text now on disk.
const tab = probe.qa('[role="tablist"] [role="tab"]').find((el) => (el.getAttribute("aria-label") || el.textContent).startsWith("util.ts"));
probe.click(tab);
const lines = () => probe.qa(".code-view-host[data-ready] .view-line")
  .sort((a, b) => parseFloat(a.style.top) - parseFloat(b.style.top))
  .map((el) => el.textContent.replace(/\u00a0/g, " "));
await probe.wait(() => lines().some((l) => l.includes("changed on disk")), { timeout: 10000, label: "new text" });
await probe.settle();
const first = probe.qa(".code-view-host .view-line").sort((a, b) => parseFloat(a.style.top) - parseFloat(b.style.top))[0];
const r = first.getBoundingClientRect();
window.__m3e.firstLine = lines()[0];
// A first press on an inactive window only activates it (WKWebView does not accept the first mouse; see
// m1-s3/04), so a click in the title row's drag zone comes first, as a person's would.
const zone = probe.titleRow().drag;
return {
  shown: lines().join("\n"),
  // A real click puts the caret in the first line, then a real "x" is typed into the read-only editor.
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(r.left + 120), y: Math.round(r.top + r.height / 2) },
    { action: "key", key: "x" },
  ],
  pass: lines().join("\n").replace(/\s+$/, "") === window.__m3e.changed.replace(/\s+$/, ""),
};
