// @screenshot ide-editor
// The real Return opened util.ts in the IDE, which came forward. Then the F6 cycle: the regions on screen
// are read here, every focus change is logged, and the runner sends a real F6 once per region (the cycle
// must come back where it started) and then a real ⇧F6.
const [enter] = __NATIVE__;
await probe.wait(() => probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode === "ide", { timeout: 5000, label: "IDE in front" });
await probe.wait(() => probe.qa('.ide-tabs-list [role="tab"]').some((el) => /util\.ts/.test(el.textContent)), { timeout: 5000, label: "util.ts editor" });
await probe.settle();
const shown = (el) => !el.closest('[hidden], [inert], [aria-hidden="true"]') && el.getBoundingClientRect().width > 0 && el.getBoundingClientRect().height > 0;
const regions = probe.qa("[data-region]").filter(shown).map((el) => el.dataset.region);
const regionOf = (el) => (el instanceof Element ? el.closest("[data-region]")?.dataset.region ?? null : null);
const start = regionOf(document.activeElement);
const at = start === null ? -1 : regions.indexOf(start);
// Outside every region the first F6 goes to the main pane (DESIGN §8.3); from there it steps forward.
const first = at < 0 ? regions.indexOf("main") : (at + 1) % regions.length;
const expected = regions.map((_, i) => regions[(first + i) % regions.length]);
expected.push(regions[(first + regions.length - 2 + regions.length) % regions.length]);
window.__s4.f6 = { regions, start, expected, log: [] };
document.addEventListener("focusin", (event) => window.__s4.f6.log.push(regionOf(event.target)));
const f6 = { action: "key", key: "f6", modifiers: ["fn"] };
return {
  enter, regions, start, expected,
  editors: probe.qa('.ide-tabs-list [role="tab"]').map((el) => el.textContent.trim()),
  native: [...regions.map(() => f6), { action: "key", key: "f6", modifiers: ["fn", "shift"] }],
  pass: regions.includes("main") && regions.includes("titlebar") && regions.length >= 3,
};
