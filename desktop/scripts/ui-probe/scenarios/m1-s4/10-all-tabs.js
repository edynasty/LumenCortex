// @screenshot all-tabs-820
// The real click opened All Tabs with the focus in its filter (in WebKit too: the field is focused once
// the popover is placed, not by autoFocus while it is still hidden), one row per tab. A filter is set in
// the field directly (input methods, as above). Then a real Return.
const [, click] = __NATIVE__;
await probe.wait(() => probe.exists(".all-tabs input"), { timeout: 3000, label: "All Tabs" });
await probe.settle();
const field = probe.q(".all-tabs input");
const focused = document.activeElement === field;
const rows = probe.qa('.all-tabs [role="option"]').length;
probe.type(field, "charlie");
await probe.wait(() => probe.qa('.all-tabs [role="option"]').length === 1, { label: "one row for charlie" });
await probe.settle();
// The list covers the title row's strip; probe.tabs() also counts the hidden IDE's editor and panel tabs.
const stripTabs = probe.qa('.lc-window > .toolbar [role="tab"]').length;
// The page's record of the Return (M2-L12): whether it arrived, as an IME key (keyCode 229 / isComposing,
// which the list ignores), where the focus was, and whether the list took it. Step 11 reports it.
window.__allTabsReturn = [];
const seen = (phase) => (event) => {
  if (event.key !== "Enter" && event.keyCode !== 13 && event.keyCode !== 229) return;
  window.__allTabsReturn.push({
    phase, key: event.key, keyCode: event.keyCode, isComposing: event.isComposing,
    target: event.target?.className ?? event.target?.nodeName ?? "", taken: event.defaultPrevented,
  });
};
window.addEventListener("keydown", seen("capture"), true);
window.addEventListener("keydown", seen("bubble"));
return {
  click: click.ok, focused, rows, stripTabs, filtered: probe.qa('.all-tabs [role="option"]').map((el) => el.textContent.trim()),
  native: [{ action: "key", key: "return" }],
  pass: focused && rows === stripTabs && stripTabs === 6,
};
