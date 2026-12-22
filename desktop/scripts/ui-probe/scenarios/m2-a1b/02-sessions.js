// @timeout 60000
// Four sessions created through Core (never started) and a fifth whose turn is still streaming ("[slow]":
// the fake model takes ~10 s), sent from the composer so this process runs it. Then All Sessions and one
// batch of real input with the window active, as a person's: a press in the title row's drag zone
// (activation), a press on Echo two's checkbox, and ⌘A. The Edit menu's Select All has the same key
// equivalent; the page sees it first only while the window is key and WKWebView is its first responder.
// Sent with the window inactive (this scenario's first run), the page did not receive it.
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
const api = probe.api;
const idle = [];
for (const goal of ["Echo one", "Echo two", "Echo three", "Echo four"]) idle.push((await api.CreateSession(goal)).id);

probe.click(probe.qa('.lc-window > .toolbar [role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer on the first tab" });
probe.type(".new-thread textarea", "[slow] Foxtrot running");
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
const running = await probe.wait(async () => (await api.GetState()).sessions.find((s) => s.goal === "[slow] Foxtrot running"), { timeout: 10000, label: "Foxtrot session" });
await probe.wait(async () => (await api.GetState()).activeRuns.some((r) => r.sessionId === running.id), { timeout: 10000, label: "Foxtrot running" });

window.__m2b = { idle, running: running.id };
probe.click('.rail .rail-btn[data-page="sessions"]');
await probe.wait(() => probe.qa(".sessions-row").length === 5, { timeout: 5000, label: "five rows" });
await probe.settle();
const check = probe.qa(".sessions-row-wrap").find((el) => el.querySelector(".sessions-row")?.getAttribute("title") === "Echo two")
  .querySelector(".sessions-row-check input").getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  ids: window.__m2b,
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(check.left + check.width / 2), y: Math.round(check.top + check.height / 2) },
    { action: "key", key: "a", modifiers: ["cmd"] },
  ],
  pass: probe.qa(".sessions-row").length === 5 && !probe.exists(".sessions-batch") && zone.length > 0,
};
