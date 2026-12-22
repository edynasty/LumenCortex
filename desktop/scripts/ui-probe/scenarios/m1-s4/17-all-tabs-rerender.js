// @timeout 25000
// @screenshot all-tabs-running
// The real ↓↓ put the cursor on the third row. The run goes on under the list: its runtime events re-render
// the strip's owner with a new tab list, and when it ends the thread behind the list grows by the stored
// reply (the conversation shows a reply once Core stores it; per-chunk streaming is not built, module 2/3).
// The "[slow]" reply takes ~10 s from the send, so the wait covers the rest of it. The cursor must still be
// on that row (before the S4-IR-F01 fix it went back to the first). Then a real Return.
const presses = __NATIVE__;
const row = () => probe.q('.all-tabs [role="option"][aria-selected="true"]');
const title = (el) => el?.querySelector(".menu-item-body")?.textContent.trim() ?? null;
await probe.settle();
const before = { index: probe.qa('.all-tabs [role="option"]').indexOf(row()), title: title(row()) };
const main = () => probe.qa('[data-region="main"]').find((el) => !el.closest("[inert], [hidden]"))?.textContent.length ?? 0;
const grownFrom = main();
await probe.wait(() => main() > grownFrom + 40, { timeout: 15000, label: "the run's reply grew behind the list" });
await probe.settle();
const after = { index: probe.qa('.all-tabs [role="option"]').indexOf(row()), title: title(row()) };
window.__s4.f01 = before.title;
return {
  presses: presses.map((press) => press.ok), before, after, grew: main() - grownFrom,
  running: (await probe.api.GetState()).activeRuns.length,
  native: [{ action: "key", key: "return" }],
  pass: before.index === 2 && after.index === 2 && after.title === before.title && probe.exists(".all-tabs"),
};
