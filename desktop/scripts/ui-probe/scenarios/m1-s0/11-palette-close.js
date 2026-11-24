// AC-N-05: the palette runs a command and closes; the same menu command then acts again.
const input = probe.q(".palette input");
probe.key("Escape", input);
await probe.wait(() => !probe.exists(".palette"), { label: "palette closed" });
await probe.menu("close-tab");
await probe.wait(() => probe.tabs().length === 2, { label: "tab A closed by the menu command" });
await probe.menu("reopen-tab");
await probe.wait(() => probe.tabs().length === 3, { label: "tab A back" });
const tabs = probe.tabs();
return { tabs, pass: tabs[1].title.startsWith("probe thread A") && tabs[1].selected };
