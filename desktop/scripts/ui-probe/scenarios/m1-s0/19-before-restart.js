// @restart
// AC-P-01 (first half): remember what is open, pin one tab, then the app is quit and started again.
const menuItems = () => probe.qa('.is-fixed-menu [role="menuitem"]');
const tabB = probe.qa('.tabstrip [role="tab"]').find((el) => el.getAttribute("aria-label").startsWith("probe thread B"));
probe.rightClick(tabB);
await probe.wait(() => menuItems().length > 0, { label: "menu" });
probe.click(menuItems().find((el) => ["固定标签页", "Pin tab"].includes(el.textContent.trim())));
await probe.wait(() => probe.tabs().some((t) => t.pinned), { label: "pinned" });
probe.click(probe.qa('.tabstrip [role="tab"]').find((el) => el.getAttribute("aria-label").startsWith("probe thread A")));
await probe.wait(() => probe.tabs().find((t) => t.selected)?.title.startsWith("probe thread A"), { label: "A active" });
await probe.sleep(700); // the store saves 300 ms after the last change
const expect = probe.tabs().map((t) => ({ title: t.title.split(",")[0], pinned: t.pinned, selected: t.selected }));
localStorage.setItem("lcx-probe-expect", JSON.stringify(expect));
return { expect, keys: probe.ls("lcx-workbench:") };
