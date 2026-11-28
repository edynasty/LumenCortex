// @screenshot step-menu
// After the real click the "单步到" menu is open under the split button: three items, each with the line
// that says where it stops, wrapped in full; the chevron says it is expanded. Nothing was sent to Core.
const [activate, click] = __NATIVE__;
const menu = () => probe.q('[role="menu"][aria-label="单步到"]');
await probe.wait(() => menu(), { timeout: 5000, label: "step menu open" });
await probe.settle();
const chevron = probe.q('.timeline [role="group"][aria-label="Agent 停住的位置"] button[aria-label="单步到"]');
const split = chevron.parentElement.getBoundingClientRect();
const box = menu().getBoundingClientRect();
const items = [...menu().querySelectorAll('[role="menuitem"]')].map((el) => ({
  label: el.querySelector(".menu-item-body > span:first-child")?.textContent,
  sub: el.querySelector(".menu-item-sub")?.textContent,
  clipped: (() => { const sub = el.querySelector(".menu-item-sub"); return sub ? sub.scrollWidth > sub.clientWidth : false; })(),
}));
const { session } = JSON.parse(localStorage.getItem("lcx-probe-m4d1"));
const agent = (await probe.api.GetHubView(session)).agents.find((a) => a.sessionId === session);
return {
  activate, click, items, expanded: chevron.getAttribute("aria-expanded"),
  menu: { left: Math.round(box.left), right: Math.round(box.right), top: Math.round(box.top) }, split: { left: Math.round(split.left), right: Math.round(split.right), bottom: Math.round(split.bottom) },
  pass: items.map((i) => i.label).join("|") === "模型回复之后|工具结束之后|下一次请求之前"
    && items[1].sub === "停在工具调用结束之后；没有工具调用时停在交付之前" && items.every((i) => !i.clipped)
    && chevron.getAttribute("aria-expanded") === "true"
    && box.top >= split.bottom && (Math.abs(box.left - split.left) <= 1 || Math.abs(box.right - split.right) <= 1)
    && agent.state === "paused",
};
