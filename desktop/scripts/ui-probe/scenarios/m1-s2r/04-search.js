// @screenshot search-results
// The real ⌘F put the focus in the search field. The query is set in the field directly: an input method
// active on this Mac would compose typed letters, so typing it is left to the manual check. Then a real
// ↓ (the second result) and a real Return.
const [find] = __NATIVE__;
const field = probe.q(".settings-page .settings-search-input");
const focused = document.activeElement === field;
probe.type(field, "model");
await probe.wait(() => probe.qa('.settings-page [role="option"]').length > 0, { label: "results" });
await probe.settle();
const results = probe.qa('.settings-page [role="option"]').map((el) => el.querySelector(".settings-result-title")?.textContent.trim());
// The item a result opens is marked for 1.5 s (module-1-shell DESIGN §7.9), which the next step may not
// start within: from the moment the mark is set, the item's wash is sampled on every frame for 1.7 s.
const alphaOf = (colour) => {
  const m = colour.match(/\/\s*([\d.]+)\s*\)$/) || colour.match(/^rgba\([^)]*,\s*([\d.]+)\)$/);
  return m ? Number(m[1]) : colour.startsWith("rgb(") ? 1 : 0;
};
window.__s2r = { located: [], samples: [], done: false };
new MutationObserver((records) => {
  for (const record of records) {
    const el = record.target;
    if (!el.hasAttribute("data-located") || window.__s2r.located.length > 0) continue;
    const t0 = performance.now();
    window.__s2r.located.push({ anchor: el.dataset.setting });
    const sample = () => {
      const t = performance.now() - t0;
      window.__s2r.samples.push({ t: Math.round(t), a: alphaOf(getComputedStyle(el).backgroundColor), on: el.hasAttribute("data-located") });
      if (t < 1700) requestAnimationFrame(sample);
      else window.__s2r.done = true;
    };
    sample();
  }
}).observe(document.body, { subtree: true, attributes: true, attributeFilter: ["data-located"] });
return {
  find, focused, results,
  native: [{ action: "key", key: "down" }, { action: "key", key: "return" }],
  pass: focused && results.length === 3,
};
