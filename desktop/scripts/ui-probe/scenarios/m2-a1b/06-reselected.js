// Five selected again by the real press and ⌘A; the bar offers Unpin (all five are pinned) and Archive.
// Then a real press on Archive.
const [activate, press, key] = __NATIVE__;
await probe.wait(() => probe.exists(".sessions-batch"), { timeout: 3000, label: "the batch bar" });
await probe.settle();
const checked = probe.qa(".sessions-row-check input").filter((el) => el.checked).length;
const buttons = probe.qa(".sessions-batch .page-bar-actions .btn");
const archive = buttons.find((el) => /^(Archive|归档)$/.test(el.textContent.trim()));
const box = archive.getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  activate, press, key, checked,
  actions: buttons.map((el) => el.textContent.trim()),
  textSelection: String(getSelection()),
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
  pass: checked === 5 && String(getSelection()) === "",
};
