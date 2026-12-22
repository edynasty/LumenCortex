// The real Escape closed the menu and gave the focus back to the row it was opened from.
const [key] = __NATIVE__;
await probe.wait(() => !probe.exists('[role="menu"]'), { timeout: 3000, label: "menu closed" });
const focused = document.activeElement?.getAttribute("title");
return { key, focused, pass: focused === "Alpha turn ends" };
