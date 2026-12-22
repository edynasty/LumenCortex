// AC-T-02: opening a thread that already has a tab focuses that tab.
const row = probe.qa(".thread-row").find((el) => (el.getAttribute("aria-label") || "").startsWith("probe thread A"));
probe.click(row);
await probe.wait(() => probe.tabs().find((t) => t.selected)?.title.startsWith("probe thread A"), { label: "tab A focused" });
const tabs = probe.tabs();
return { tabs, pass: tabs.length === 3 };
