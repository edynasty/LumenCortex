// @screenshot sessions-opened-thread
// The real click opened the failed session: its tab is in front with the conversation. Back on the All
// Sessions tab the board is still the board (the tab's position), and a real ⌘F is sent: WKWebView has no
// find of its own, and the page takes the key only while it is in front.
const [activate, click] = __NATIVE__;
const selected = () => probe.q('.lc-window > .toolbar [role="tab"][aria-selected="true"]');
await probe.wait(() => selected()?.textContent.includes("Bravo provider error"), { timeout: 5000, label: "Bravo's tab in front" });
await probe.wait(() => !probe.exists(".sessions-page") || probe.q(".sessions-page").getBoundingClientRect().width === 0, { timeout: 3000, label: "All Sessions away" });
await probe.settle();
const opened = selected().textContent.trim();
const sessionsTab = probe.qa('.lc-window > .toolbar [role="tab"]').find((el) => /All sessions|全部会话/.test(el.textContent));
probe.click(sessionsTab);
await probe.wait(() => probe.qa(".sessions-card").length === 4, { timeout: 5000, label: "the board again" });
await probe.settle();
return {
  activate, click, opened, back: selected()?.textContent.trim(),
  native: [{ action: "key", key: "f", modifiers: ["cmd"] }],
  pass: opened.includes("Bravo provider error") && probe.qa(".sessions-col").length === 4,
};
