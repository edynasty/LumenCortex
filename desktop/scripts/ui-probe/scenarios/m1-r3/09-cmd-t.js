// ⌘T (File > New Tab) brings the New thread tab forward. Then a thread tab is made active and a real ⌘W
// is sent: it must close that tab, not hide the window.
const [key] = __NATIVE__;
const home = await probe.wait(() => probe.tabs()[0].selected && probe.exists(".new-thread textarea"), { timeout: 3000, label: "New thread tab after ⌘T" })
  .then(() => true).catch(() => false);
const thread = probe.qa('[role="tab"]')[2];
probe.click(thread);
await probe.wait(() => probe.tabs()[2].selected, { label: "third tab active" });
window.__r3.count = probe.tabs().length;
window.__r3.closing = thread.id;
return {
  home, appActive: key.active, closing: thread.id, count: window.__r3.count,
  native: [{ action: "key", key: "w", modifiers: ["cmd"] }],
  pass: home,
};
