// Back on the All Sessions tab the board is still the board (the tab's position), and a real ⌘F is sent:
// WKWebView has no find of its own, and the page takes the key only while it is in front.
const selected = () => probe.q('.lc-window > .toolbar [role="tab"][aria-selected="true"]');
const sessionsTab = probe.qa('.lc-window > .toolbar [role="tab"]').find((el) => /All sessions|全部会话/.test(el.textContent));
probe.click(sessionsTab);
await probe.wait(() => probe.qa(".sessions-card").length === 4, { timeout: 5000, label: "the board again" });
await probe.settle();
return {
  back: selected()?.textContent.trim(),
  native: [{ action: "key", key: "f", modifiers: ["cmd"] }],
  pass: probe.qa(".sessions-col").length === 4,
};
