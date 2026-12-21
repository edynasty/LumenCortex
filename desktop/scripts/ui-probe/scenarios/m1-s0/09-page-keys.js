// AC-N-03: the keys the page owns, sent as DOM key events. Order now: [New thread, A, B], B active, A on Changes.
const selected = () => probe.tabs().findIndex((t) => t.selected);
document.activeElement?.blur?.();
const out = {};
out.cmd2 = probe.key("Meta+2", document.body);          // second tab = A
await probe.wait(() => selected() === 1, { label: "⌘2" });
out.cmd9 = probe.key("Meta+9", document.body);          // last tab = B
await probe.wait(() => selected() === 2, { label: "⌘9" });
out.prev = probe.key("Alt+Meta+ArrowLeft", document.body);   // by position: A
await probe.wait(() => selected() === 1, { label: "⌥⌘←" });
out.next = probe.key("Alt+Meta+ArrowRight", document.body);  // B
await probe.wait(() => selected() === 2, { label: "⌥⌘→" });
out.ctrlTab = probe.key("Control+Tab", document.body);  // most recently used before B = A
await probe.wait(() => selected() === 1, { label: "⌃Tab" });
probe.keyUp("Control");
await probe.sleep(100);
out.afterCycle = selected();
out.back = probe.key("Meta+BracketLeft", document.body);     // A was on Changes: back to Conversation
const radios = () => probe.qa('.page-bar-actions [role="radiogroup"] [role="radio"]');
await probe.wait(() => radios()[0].getAttribute("aria-checked") === "true", { label: "⌘[" });
out.cmd7 = probe.key("Meta+7", document.body);          // no seventh tab: the key is left alone
out.unbound = probe.key("Meta+y", document.body);
// In a text field ⌥⌘→ belongs to the field.
probe.click(probe.qa('.tabstrip [role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer" });
probe.q(".new-thread textarea").focus();
out.inInput = probe.key("Alt+Meta+ArrowRight", probe.q(".new-thread textarea"));
await probe.sleep(150);
out.afterInput = selected();
return {
  ...out,
  pass: out.cmd2 && out.cmd9 && out.prev && out.next && out.ctrlTab && out.afterCycle === 1 && out.back
    && out.cmd7 === false && out.unbound === false && out.inInput === false && out.afterInput === 0,
};
