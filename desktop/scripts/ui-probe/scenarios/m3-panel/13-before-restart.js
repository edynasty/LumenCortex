// @restart
// Escape closed the drawer. The window is widened again, which docks the panel again (its open state is a
// remembered preference, DESIGN.md §3.1), and the app is quit and started again: the panel's tabs are
// remembered per project (store v2, `ide.chat`), drafts are not.
const visible = (selector) => {
  const el = probe.q(selector);
  if (!el) return false;
  const box = el.getBoundingClientRect();
  return box.width > 0 && box.height > 0 && getComputedStyle(el).visibility !== "hidden";
};
await probe.wait(() => !visible(".drawer .agent-panel"), { timeout: 5000, label: "drawer closed" });
await probe.resize(1440, 900);
await probe.wait(() => visible(".inspector-slot .agent-panel"), { timeout: 5000, label: "panel docked again" });
await probe.sleep(700); // the store saves 300 ms after the last change
const expect = {
  mode: probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode,
  tabs: probe.qa('.agent-panel [role="tab"]').map((el) => ({ title: el.textContent.trim(), active: el.getAttribute("aria-selected") === "true" })),
};
localStorage.setItem("lcx-probe-expect-m3", JSON.stringify(expect));
return { expect, keys: probe.ls("lcx-workbench:"), pass: expect.mode === "ide" && expect.tabs.some((tab) => tab.active && tab.title.includes(window.__m3.text)) };
