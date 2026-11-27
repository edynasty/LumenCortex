// The real press on Pin pinned the five in Core, one after another, and kept the selection: the bar now
// offers Unpin in its place (its own undo). WebKit focuses no button without a tabindex on a click, so the
// focus is on the nearest focusable ancestor: the batch bar (DESIGN §3.8), not the body. A real Esc
// follows; it reaches the page only if the focus is inside the list or the bar.
const [activate, press] = __NATIVE__;
const ids = [...window.__m2b.idle, window.__m2b.running];
await probe.wait(async () => {
  const listed = await probe.api.ListSessions(500, 0);
  return ids.every((id) => {
    const s = listed.find((item) => item.id === id);
    const metadata = typeof s?.metadata === "string" ? JSON.parse(s.metadata) : s?.metadata;
    return metadata?.ui?.pinned === true;
  });
}, { timeout: 5000, label: "five pinned in Core" });
await probe.wait(() => probe.qa(".sessions-batch .page-bar-actions .btn").some((el) => /^(Unpin|取消固定)$/.test(el.textContent.trim())), { timeout: 3000, label: "Unpin in the bar" });
const focus = document.activeElement === document.body ? "body" : document.activeElement?.className ?? "";
const inBar = !!document.activeElement?.closest(".sessions-batch");
const checked = probe.qa(".sessions-row-check input").filter((el) => el.checked).length;
return {
  activate, press, focus, inBar, checked,
  actions: probe.qa(".sessions-batch .page-bar-actions .btn").map((el) => el.textContent.trim()),
  native: [{ action: "key", key: "escape" }],
  pass: inBar && checked === 5,
};
