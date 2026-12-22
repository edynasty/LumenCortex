// @screenshot sessions-opened-thread
// The real click opened the failed session: its tab is in front with the conversation, whose messages
// are drawn before the snapshot.
const [activate, click] = __NATIVE__;
const selected = () => probe.q('.lc-window > .toolbar [role="tab"][aria-selected="true"]');
await probe.wait(() => selected()?.textContent.includes("Bravo provider error"), { timeout: 5000, label: "Bravo's tab in front" });
await probe.wait(() => !probe.exists(".sessions-page") || probe.q(".sessions-page").getBoundingClientRect().width === 0, { timeout: 3000, label: "All Sessions away" });
const drawn = () => probe.qa(".msg-user, .msg-assistant").some((el) => el.getClientRects().length > 0 && !el.closest(".is-away, [hidden]"));
await probe.wait(drawn, { timeout: 5000, label: "the thread's messages drawn" });
await probe.settle();
const opened = selected().textContent.trim();
return {
  activate, click, opened,
  pass: opened.includes("Bravo provider error"),
};
