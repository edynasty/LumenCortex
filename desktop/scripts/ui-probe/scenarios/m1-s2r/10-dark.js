// @screenshot general-dark
// General in the dark theme, chosen with the pane's own Theme control: the scope tags beside the section
// headings, the groups of the navigation and the search field.
probe.click(probe.qa(".settings-page .settings-nav-item").find((el) => /^(通用|General)/.test(el.textContent.trim())));
await probe.wait(() => probe.exists('.settings-page [data-setting="general.theme"]'), { label: "general pane" });
const theme = probe.q('.settings-page [data-setting="general.theme"]');
probe.click(Array.from(theme.querySelectorAll("button, [role='radio']")).find((el) => /(深色|Dark)/.test(el.getAttribute("title") || el.textContent)));
await probe.wait(() => probe.theme() === "dark", { label: "dark theme" });
await probe.settle();
const scopeTags = probe.qa(".settings-page .pane-section h4 .scope-tag").map((el) => el.textContent.trim());
return { theme: probe.theme(), scopeTags, pass: probe.theme() === "dark" && scopeTags.length === 2 };
