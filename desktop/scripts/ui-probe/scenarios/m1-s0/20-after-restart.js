// @screenshot after-restart
// @timeout 30000
// AC-P-01, AC-P-04: after a restart the tabs, their order, the pin and the active tab are back; nothing but structure was stored.
await probe.wait(() => probe.exists('[role="tablist"]'), { timeout: 20000, label: "tab strip" });
const expect = JSON.parse(localStorage.getItem("lcx-probe-expect") || "[]");
await probe.wait(() => probe.tabs().length === expect.length, { timeout: 10000, label: "tabs restored" });
await probe.settle();
const got = probe.tabs().map((t) => ({ title: t.title.split(",")[0], pinned: t.pinned, selected: t.selected }));
const keys = probe.ls("lcx-workbench:");
const stored = keys.map((k) => localStorage.getItem(k)).join("\n");
const leaks = ["probe reply", "part 39", "probe-only-not-a-secret"].filter((needle) => stored.includes(needle));
return {
  expect, got, keys, storedChars: stored.length, leaks,
  pass: JSON.stringify(got) === JSON.stringify(expect) && keys.length === 1 && leaks.length === 0 && stored.length < 256 * 1024,
};
