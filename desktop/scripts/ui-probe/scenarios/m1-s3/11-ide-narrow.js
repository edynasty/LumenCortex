// @screenshot s3-ide-dark-560
// The IDE came back as it was left (its editors, Source Control, its open panel with the same terminal).
// At 560 the switch shows icons only and the title row keeps its 40px geometry and a drag zone of at
// least 48px, with no horizontal overflow.
const [key] = __NATIVE__;
await probe.wait(() => probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode === "ide", { timeout: 5000, label: "IDE in front" });
const editors = probe.qa('.ide-tabs-list [role="tab"]').map((el) => el.textContent.trim());
const scm = probe.exists(".ide-scm-section");
const panel = (() => { const el = probe.q(".bottom-dock"); return Boolean(el) && !el.hidden; })();
const sameTerminal = probe.q(".xterm")?.dataset.probe === "s3-shell";
await probe.resize(560, 760);
await probe.settle();
const row = probe.titleRow();
const compact = probe.q(".mode-switch").classList.contains("is-compact");
const overflow = document.documentElement.scrollWidth > document.documentElement.clientWidth;
return {
  key, editors, scm, panel, sameTerminal, starts: window.__s3.starts, compact, overflow, row, inner: [innerWidth, innerHeight],
  pass: editors.length === 2 && scm && panel && sameTerminal && window.__s3.starts === 1 && compact && !overflow
    && row.height === 40 && row.maxCentreOffset <= 0.5 && row.controlHeights.length === 1 && row.controlHeights[0] === 28 && row.drag.length >= 48,
};
