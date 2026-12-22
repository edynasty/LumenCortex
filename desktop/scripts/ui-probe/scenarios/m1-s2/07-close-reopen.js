// @screenshot reopened
// @timeout 20000
// The menu's Close Tab closes the Settings tab; the Settings command reopens it.
// The settings view stays mounted (hidden) after its tab closes, so "gone" means not visible.
const shownRegion = () => probe.qa('[role="region"][aria-label="设置"], [role="region"][aria-label="Settings"]').find((el) => !el.closest("[hidden]"));
probe.menu("close-tab");
await probe.wait(() => !shownRegion(), { label: "settings closed" });
const closed = !shownRegion();
probe.menu("settings");
await probe.wait(() => shownRegion(), { label: "settings reopened" });
await probe.settle();
return { closed, reopened: true, pass: closed };
