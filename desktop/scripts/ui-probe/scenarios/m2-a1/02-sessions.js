// @timeout 60000
// Four sessions in four states, all through the real Core: one created and never started (Core's
// CreateSession, as a task proposal leaves it), one whose turn ended, one whose model request failed
// ("[fail]": the fake model answers 400), and one still streaming ("[slow]": ~10 s). Then the rail's All
// Sessions entry, while the slow run is still going.
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
const api = probe.api;
const created = await api.CreateSession("Charlie not started");

const send = async (text) => {
  const before = probe.tabs().length;
  probe.click(probe.qa('.lc-window > .toolbar [role="tab"]')[0]);
  await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer on the first tab" });
  probe.type(".new-thread textarea", text);
  await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
  probe.click(".new-thread .send-btn");
  await probe.wait(() => probe.tabs().length === before + 1, { timeout: 10000, label: `tab for ${text}` });
  return probe.wait(async () => (await api.GetState()).sessions.find((s) => s.goal === text), { timeout: 10000, label: `session ${text}` });
};
const status = async (id) => (await api.GetSession(id)).status;

const alpha = await send("Alpha turn ends");
await probe.wait(async () => (await status(alpha.id)) === "completed", { timeout: 20000, label: "Alpha completed" });
const bravo = await send("[fail] Bravo provider error");
await probe.wait(async () => (await status(bravo.id)) === "failed", { timeout: 20000, label: "Bravo failed" });
const delta = await send("[slow] Delta long run");
await probe.wait(async () => (await api.GetState()).activeRuns.some((r) => r.sessionId === delta.id), { timeout: 10000, label: "Delta running" });

window.__m2 = { ids: { alpha: alpha.id, bravo: bravo.id, created: created.id, delta: delta.id } };
probe.click('.rail .rail-btn[data-page="sessions"]');
await probe.wait(() => probe.exists(".sessions-page"), { timeout: 5000, label: "All Sessions page" });
const statuses = {};
for (const [name, id] of Object.entries(window.__m2.ids)) statuses[name] = await status(id);
return {
  statuses, lang: probe.lang(),
  pass: statuses.alpha === "completed" && statuses.bravo === "failed" && statuses.created === "created" && statuses.delta === "running",
};
