// @screenshot s3-ide-light-1440-restored
// @timeout 30000
// After the restart the IDE is in front again with its editors, the active one and Source Control, in
// the light theme. The terminal is not restored (it never is: a new start has no shell until one is
// opened) and nothing but structure was stored: no model output, no terminal output, no draft.
await probe.wait(() => probe.exists(".mode-switch"), { timeout: 20000, label: "title row" });
await probe.resize(1440, 900);
const expect = JSON.parse(localStorage.getItem("lcx-probe-expect") || "{}");
await probe.wait(() => probe.qa('.ide-tabs-list [role="tab"]').length === (expect.editors ?? []).length, { timeout: 10000, label: "editors restored" });
await probe.settle();
const got = {
  mode: probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode,
  editors: probe.qa('.ide-tabs-list [role="tab"]').map((el) => ({ title: el.textContent.trim(), active: el.getAttribute("aria-selected") === "true" })),
  view: probe.q('.lc-window .rail .rail-btn.is-active')?.getAttribute("aria-label")?.replace(/ \(\d+\)$/, ""),
};
const panel = (() => { const el = probe.q(".bottom-dock"); return Boolean(el) && !el.hidden; })();
const keys = probe.ls("lcx-workbench:");
const stored = keys.map((k) => localStorage.getItem(k)).join("\n");
const leaks = ["part 39", "probe reply", "s3-42", "S3 draft that survives"].filter((needle) => stored.includes(needle));
return {
  expect, got, theme: probe.theme(), panel, terminal: probe.exists(".xterm"), keys, storedChars: stored.length, leaks,
  pass: got.mode === "ide" && JSON.stringify(got) === JSON.stringify(expect) && probe.theme() === "light" && !panel
    && !probe.exists(".xterm") && leaks.length === 0 && stored.length < 256 * 1024,
};
