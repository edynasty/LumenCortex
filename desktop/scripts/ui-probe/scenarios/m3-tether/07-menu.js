// @screenshot tether-menu-1440
// @timeout 15000
// The real click opened the checkout menu: "跟随当前会话" checked, then the project checkout and A's
// worktree (checked) as choices, read from Core when the menu opened. Real input again: a press on the
// menu's separator (inside the menu, so it does not dismiss it; it only activates the window) and a click
// that pins the project checkout.
const { runtime } = window.__m3t;
const menu = () => probe.q('[role="menu"][aria-label="IDE 检出"]');
await probe.wait(() => menu(), { timeout: 5000, label: "menu" });
await probe.wait(() => !probe.qa('[role="menu"] [role^="menuitem"]').some((el) => el.textContent.includes("正在读取")), { timeout: 5000, label: "choices read" });
await probe.settle();
const items = probe.qa('[role="menu"] [role^="menuitem"]').map((el) => ({ role: el.getAttribute("role"), checked: el.getAttribute("aria-checked"), text: el.textContent.trim() }));
const project = probe.qa('[role="menu"] [role="menuitemradio"]').find((el) => el.textContent.startsWith("项目检出"));
const box = project.getBoundingClientRect();
const sep = probe.rect('[role="menu"] [role="separator"]');
return {
  clicks: __NATIVE__.map((click) => ({ at: click.at, activeAfter: click.activeAfter })), items,
  native: [
    { action: "click", x: Math.round(sep.x + sep.width / 2), y: Math.round(sep.y + sep.height / 2) },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
  pass: items[0]?.role === "menuitemcheckbox" && items[0]?.checked === "true"
    && items.some((item) => item.text.startsWith("项目检出") && item.checked === "false")
    && items.some((item) => item.text.startsWith(runtime.branch) && item.checked === "true"),
};
