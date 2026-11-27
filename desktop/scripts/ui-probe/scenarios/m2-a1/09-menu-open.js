// @screenshot sessions-row-menu-700
// The real right-click opened the app's session menu at the pointer, the same four items as a sidebar
// thread row, its first item focused, the row marked; a real click on Archive follows. Each native batch
// starts with the window inactive (the runner hands activation back), so its first press only activates
// it: that press goes to the menu's separator, inside the menu, where it cannot dismiss it either way.
const [activate, secondary] = __NATIVE__;
await probe.wait(() => probe.exists('[role="menu"]'), { timeout: 3000, label: "the session menu" });
await probe.settle();
const menu = probe.q('[role="menu"]');
const items = probe.qa('[role="menu"] [role="menuitem"]');
const labels = items.map((el) => el.textContent.trim());
const box = menu.getBoundingClientRect();
const separator = probe.q('[role="menu"] [role="separator"]').getBoundingClientRect();
const archive = items[2].getBoundingClientRect();
const marked = probe.q(".sessions-row-wrap.is-menu-open .sessions-row")?.getAttribute("title");
const centre = (rect) => ({ x: Math.round(rect.left + rect.width / 2), y: Math.round(rect.top + rect.height / 2) });
return {
  activate, secondary, labels, marked,
  focused: document.activeElement === items[0],
  // At the pointer (the menu flips only when it would leave the window).
  at: { x: Math.round(box.left), y: Math.round(box.top) },
  inside: box.right <= innerWidth && box.bottom <= innerHeight,
  native: [{ action: "click", ...centre(separator) }, { action: "click", ...centre(archive) }],
  pass: labels.length === 4 && marked === "Charlie not started" && document.activeElement === items[0] &&
    box.right <= innerWidth && box.bottom <= innerHeight,
};
