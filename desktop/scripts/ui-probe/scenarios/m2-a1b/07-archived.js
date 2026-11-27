// @screenshot sessions-batch-archived
// The real click on Archive went through Core one session after another: Core lists the four idle
// sessions archived and the running one not, the notice says four archived and one running skipped, the
// four left All for Archived, and the selection went with them. Then a real click on the notice's Undo,
// after one in the drag zone to activate the window (the notice holds 8 s; this step takes about one).
const [activate, click] = __NATIVE__;
const { idle, running } = window.__m2b;
await probe.wait(() => probe.exists(".notice-toast[data-state=\"open\"]"), { timeout: 5000, label: "the notice" });
await probe.wait(() => probe.qa(".sessions-row").length === 1, { timeout: 5000, label: "one row left" });
const notice = probe.q(".notice-toast-text")?.textContent.trim();
const archived = async () => {
  const listed = await probe.api.ListSessions(500, 0);
  const ui = (id) => {
    const s = listed.find((item) => item.id === id);
    const metadata = typeof s?.metadata === "string" ? JSON.parse(s.metadata) : s?.metadata;
    return metadata?.ui?.archived === true;
  };
  return { idle: idle.map(ui), running: ui(running) };
};
const core = await archived();
const counts = Object.fromEntries(probe.qa(".sessions-folder").map((el) => [el.dataset.folder, Number(el.querySelector(".list-row-meta")?.textContent)]));
const undo = probe.qa(".notice-toast .btn, .notice-toast button").find((el) => /^(Undo|撤销)$/.test(el.textContent.trim()));
const box = undo.getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  activate, click, notice, core, counts,
  left: probe.q(".sessions-row")?.getAttribute("title"),
  bar: probe.exists(".sessions-batch"),
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
  pass: core.idle.every(Boolean) && core.running === false && counts.archived === 4 && counts.all === 1 && !probe.exists(".sessions-batch") &&
    /4/.test(notice) && /1/.test(notice) && /(skipped|跳过)/.test(notice),
};
