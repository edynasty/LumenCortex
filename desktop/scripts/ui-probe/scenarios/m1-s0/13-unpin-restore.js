// Restores the layout the later steps expect: [New thread, A, B], nothing pinned.
const menuItems = () => probe.qa('.is-fixed-menu [role="menuitem"]');
const tabB = probe.qa('.tabstrip [role="tab"]').find((el) => el.getAttribute("aria-label").startsWith("probe thread B"));
probe.rightClick(tabB);
await probe.wait(() => menuItems().length > 0, { label: "menu" });
probe.click(menuItems().find((el) => ["取消固定", "Unpin tab"].includes(el.textContent.trim())));
await probe.wait(() => !probe.tabs().some((t) => t.pinned), { label: "unpinned" });
await probe.menu("reopen-tab");
await probe.wait(() => probe.tabs().length === 3, { label: "A reopened" });
const tabs = probe.tabs();
return { tabs, pass: tabs.length === 3 && !tabs.some((t) => t.pinned) };
