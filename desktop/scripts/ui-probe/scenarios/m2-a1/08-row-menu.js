// The session menu from a real secondary click (module-2-agents DESIGN §3.4): one click in the title row's
// drag zone activates the window, then a right-button press on the never-started session's row. WebKit
// would show its own context menu (Reload, Inspect Element) unless the page takes the contextmenu event.
const row = () => probe.qa(".sessions-row").find((el) => el.getAttribute("title") === "Charlie not started");
await probe.wait(() => row(), { timeout: 3000, label: "Charlie's row" });
const box = row().querySelector(".sessions-title").getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "rightClick", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
  pass: zone.length > 0 && !probe.exists('[role="menu"]'),
};
