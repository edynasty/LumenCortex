// @screenshot closed-a
// AC-T-03, AC-T-06: closing the active tab focuses the most recently used one; the thread itself is untouched.
const before = await probe.api.GetState();
const a = before.sessions.find((s) => s.goal.startsWith("probe thread A"));
const tabA = probe.qa('.tabstrip [role="tab"]').find((el) => el.getAttribute("aria-label").startsWith("probe thread A"));
probe.click(tabA.querySelector(".tab-close"));
await probe.wait(() => probe.tabs().length === 2, { label: "tab closed" });
await probe.settle();
const tabs = probe.tabs();
const after = await probe.api.GetState();
const still = after.sessions.find((s) => s.id === a.id);
const page = await probe.api.MessagePage(a.id, -1, 50);
const listed = probe.qa(".thread-row").some((el) => (el.getAttribute("aria-label") || "").startsWith("probe thread A"));
return {
  tabs, statusBefore: a.status, statusAfter: still?.status, messages: page.messages.length, listed,
  dialogs: probe.qa('[role="dialog"]').length,
  pass: tabs.find((t) => t.selected)?.title.startsWith("probe thread B") && still && still.status === a.status
    && page.messages.length >= 2 && listed,
};
