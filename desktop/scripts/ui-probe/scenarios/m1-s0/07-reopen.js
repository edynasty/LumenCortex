// AC-T-08, AC-N-06: the menu bar owns ⇧⌘T, so the page ignores the key; the menu command reopens the tab where it was.
const prevented = probe.key("Shift+Meta+t", document.body);
await probe.sleep(200);
const afterKey = probe.tabs().length;
await probe.menu("reopen-tab");
await probe.wait(() => probe.tabs().length === 3, { label: "tab reopened" });
const tabs = probe.tabs();
return {
  prevented, afterKey, tabs,
  pass: prevented === false && afterKey === 2 && tabs[1].title.startsWith("probe thread A") && tabs[1].selected,
};
