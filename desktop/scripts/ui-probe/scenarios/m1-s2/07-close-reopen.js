// @screenshot reopened
// @timeout 20000
// The menu's Close Tab closes the Settings tab; the Settings command reopens it.
probe.menu("close-tab");
await probe.wait(() => !probe.exists('[role="region"][aria-label="设置"], [role="region"][aria-label="Settings"]'), { label: "settings closed" });
const closed = !probe.exists('[role="region"][aria-label="设置"], [role="region"][aria-label="Settings"]');
probe.menu("settings");
await probe.wait(() => probe.exists('[role="region"][aria-label="设置"], [role="region"][aria-label="Settings"]'), { label: "settings reopened" });
await probe.settle();
return { closed, reopened: true, pass: closed };
