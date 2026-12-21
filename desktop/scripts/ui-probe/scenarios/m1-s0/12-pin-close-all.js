// @screenshot pinned
// AC-T-09, AC-T-04: a pinned tab and the first tab survive Close all; the first tab offers no Close.
const labelOf = (el) => el.textContent.trim();
const menuItems = () => probe.qa('.is-fixed-menu [role="menuitem"]');
const choose = async (names) => {
  await probe.wait(() => menuItems().length > 0, { label: "context menu" });
  const item = menuItems().find((el) => names.includes(labelOf(el)));
  if (!item) throw new Error(`no menu item among ${menuItems().map(labelOf).join(" | ")}`);
  probe.click(item);
  await probe.wait(() => menuItems().length === 0, { label: "menu closed" });
};
const tab = (prefix) => probe.qa('.tabstrip [role="tab"]').find((el) => el.getAttribute("aria-label").startsWith(prefix));
probe.rightClick(probe.qa('.tabstrip [role="tab"]')[0]);
await probe.wait(() => menuItems().length > 0, { label: "first tab menu" });
const firstTabMenu = menuItems().map(labelOf);
probe.key("Escape", document.activeElement);
await probe.wait(() => menuItems().length === 0, { label: "menu dismissed" });
probe.rightClick(tab("probe thread B"));
await choose(["固定标签页", "Pin tab"]);
await probe.wait(() => probe.tabs().find((t) => t.title.startsWith("probe thread B"))?.pinned, { label: "B pinned" });
const afterPin = probe.tabs();
probe.rightClick(tab("probe thread A"));
await choose(["关闭全部标签页", "Close all tabs"]);
await probe.wait(() => probe.tabs().length === 2, { label: "close all" });
await probe.settle();
const afterCloseAll = probe.tabs();
return {
  firstTabMenu, afterPin, afterCloseAll,
  pass: !firstTabMenu.some((label) => ["关闭标签页", "Close tab", "固定标签页", "Pin tab"].includes(label))
    && afterPin[1].title.startsWith("probe thread B") && afterPin[1].pinned
    && afterCloseAll.length === 2 && afterCloseAll[1].pinned && afterCloseAll[1].title.startsWith("probe thread B"),
};
