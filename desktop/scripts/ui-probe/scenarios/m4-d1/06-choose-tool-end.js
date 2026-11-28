// "工具结束之后" is chosen with a real mouse click. The runner hands activation back after step 04, so a
// first real click activates the window; it lands on the menu's own padding, which does nothing and,
// being inside the menu, does not dismiss it.
const menu = probe.q('[role="menu"][aria-label="单步到"]');
const frame = menu.getBoundingClientRect();
const item = [...menu.querySelectorAll('[role="menuitem"]')].find((el) => el.textContent.startsWith("工具结束之后"));
const box = item.getBoundingClientRect();
return {
  native: [
    { action: "click", x: Math.round(frame.left + frame.width / 2), y: Math.round(frame.top + 2) },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
};
