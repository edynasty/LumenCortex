// @timeout 60000
// Four sessions in four states, all through the real Core (as in m2-a1): one created and never started,
// one whose turn ended, one whose model request failed ("[fail]": the fake model answers 400), and one
// still streaming ("[slow]": ~10 s). Then back to the home tab while the slow run is still going.
const api = probe.api;
const created = await api.CreateSession("Charlie not started");
const homeTab = () => probe.qa('.lc-window > .toolbar [role="tab"]')[0];

const send = async (text) => {
  const before = probe.tabs().length;
  probe.click(homeTab());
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
probe.click(homeTab());
await probe.wait(() => probe.exists(".home-section"), { timeout: 5000, label: "home sections" });
const statuses = {};
for (const [name, id] of Object.entries(window.__m2.ids)) statuses[name] = await status(id);
return {
  statuses,
  pass: statuses.alpha === "completed" && statuses.bravo === "failed" && statuses.created === "created" && statuses.delta === "running",
};
