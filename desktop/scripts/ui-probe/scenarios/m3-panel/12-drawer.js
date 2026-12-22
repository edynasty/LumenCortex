// @screenshot panel-drawer-dark-900
// ⌘L opened the panel as a drawer over the editors, on the same conversation, with the caret in its
// composer. Then a real Escape: in a drawer the key is the drawer's, and it closes.
const visible = (selector) => {
  const el = probe.q(selector);
  if (!el) return false;
  const box = el.getBoundingClientRect();
  return box.width > 0 && box.height > 0 && getComputedStyle(el).visibility !== "hidden";
};
await probe.wait(() => visible(".drawer .agent-panel"), { timeout: 5000, label: "drawer" });
await probe.settle();
const composer = probe.q(".drawer .agent-panel textarea");
const selected = probe.q('.drawer .agent-panel [role="tab"][aria-selected="true"]')?.textContent.trim();
return {
  focus: document.activeElement === composer, selected,
  native: [{ action: "key", key: "escape" }],
  pass: document.activeElement === composer && Boolean(selected?.includes(window.__m3.text)),
};
