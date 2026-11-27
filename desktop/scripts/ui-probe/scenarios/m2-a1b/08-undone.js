// @screenshot sessions-batch-undone
// The real click on Undo restored exactly the four in Core (the running one was never archived), the
// notice says so and offers no second Undo, and the five rows are back in All. Then a query in the search
// field, and real input with the window active: a press in the field, ⌘A. The field's own select-all.
const [activate, click] = __NATIVE__;
const { idle, running } = window.__m2b;
await probe.wait(() => /(Restored|已恢复)/.test(probe.q(".notice-toast-text")?.textContent ?? ""), { timeout: 5000, label: "the undo notice" });
await probe.wait(() => probe.qa(".sessions-row").length === 5, { timeout: 5000, label: "five rows again" });
await probe.settle();
const listed = await probe.api.ListSessions(500, 0);
const archived = (id) => {
  const s = listed.find((item) => item.id === id);
  const metadata = typeof s?.metadata === "string" ? JSON.parse(s.metadata) : s?.metadata;
  return metadata?.ui?.archived === true;
};
const notice = probe.q(".notice-toast-text")?.textContent.trim();
const secondUndo = probe.qa(".notice-toast button").some((el) => /^(Undo|撤销)$/.test(el.textContent.trim()));
const field = probe.q(".sessions-search input");
probe.type(field, "Echo");
await probe.wait(() => probe.qa(".sessions-row").length === 4, { timeout: 3000, label: "four matches" });
const box = field.getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  activate, click, notice, secondUndo,
  core: { idle: idle.map(archived), running: archived(running) },
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
    { action: "key", key: "a", modifiers: ["cmd"] },
  ],
  pass: idle.every((id) => !archived(id)) && !archived(running) && /4/.test(notice) && !secondUndo,
};
