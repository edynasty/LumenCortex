// @screenshot home-opened-thread
// The real click opened the failed session: its tab is in front with the conversation drawn.
const [activate, click] = __NATIVE__;
const selected = () => probe.q('.lc-window > .toolbar [role="tab"][aria-selected="true"]');
await probe.wait(() => selected()?.textContent.includes("Bravo provider error"), { timeout: 5000, label: "Bravo's tab in front" });
const drawn = () => probe.qa(".msg-user, .msg-assistant").some((el) => el.getClientRects().length > 0 && !el.closest(".is-away, [hidden]"));
await probe.wait(drawn, { timeout: 5000, label: "the thread's messages drawn" });
await probe.settle();
return { activate, click, opened: selected().textContent.trim(), pass: selected().textContent.includes("Bravo provider error") };
