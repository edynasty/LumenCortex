// @restart
// What the IDE workspace looks like is remembered per project (store v2): the light theme is chosen for
// the next start, the window is widened again, and the app is quit and started again.
await probe.resize(1440, 900);
localStorage.setItem("lcx-theme", "light");
await probe.sleep(700); // the store saves 300 ms after the last change
const expect = {
  mode: probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode,
  editors: probe.qa('.ide-tabs-list [role="tab"]').map((el) => ({ title: el.textContent.trim(), active: el.getAttribute("aria-selected") === "true" })),
  view: probe.q('.lc-window .rail .rail-btn.is-active')?.getAttribute("aria-label")?.replace(/ \(\d+\)$/, ""),
};
localStorage.setItem("lcx-probe-expect", JSON.stringify(expect));
return { expect, keys: probe.ls("lcx-workbench:") };
