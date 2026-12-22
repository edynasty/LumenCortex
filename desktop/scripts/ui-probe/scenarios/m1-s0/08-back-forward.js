// @screenshot changes-view
// AC-N-01, AC-N-02: Conversation → Changes pushes history on this tab only; Back / Forward walk it and go inert at the ends.
const radios = () => probe.qa('.page-bar-actions [role="radiogroup"] [role="radio"]');
const view = () => radios().findIndex((el) => el.getAttribute("aria-checked") === "true");
const nav = () => probe.qa(".toolbar-nav .icon-btn").map((el) => el.getAttribute("aria-disabled") === "true");
const start = { view: view(), nav: nav() };
probe.click(radios()[1]);
await probe.wait(() => view() === 1, { label: "changes view" });
await probe.settle();
const onChanges = { view: view(), nav: nav() };
probe.click(probe.qa(".toolbar-nav .icon-btn")[0]);
await probe.wait(() => view() === 0, { label: "back to conversation" });
const afterBack = { view: view(), nav: nav() };
probe.click(probe.qa(".toolbar-nav .icon-btn")[1]);
await probe.wait(() => view() === 1, { label: "forward to changes" });
const afterForward = { view: view(), nav: nav() };
// The other thread's tab has no history of its own.
const tabB = probe.qa('.tabstrip [role="tab"]').find((el) => el.getAttribute("aria-label").startsWith("probe thread B"));
probe.click(tabB);
await probe.wait(() => probe.tabs().find((t) => t.selected)?.title.startsWith("probe thread B"), { label: "tab B" });
const onB = { view: view(), nav: nav() };
return {
  start, onChanges, afterBack, afterForward, onB,
  pass: start.view === 0 && start.nav[0] && start.nav[1]
    && onChanges.view === 1 && !onChanges.nav[0] && onChanges.nav[1]
    && afterBack.view === 0 && afterBack.nav[0] && !afterBack.nav[1]
    && afterForward.view === 1
    && onB.view === 0 && onB.nav[0] && onB.nav[1],
};
