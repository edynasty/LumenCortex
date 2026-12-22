// @screenshot binary
// @timeout 20000
// The binary file opened with Go to File: no text model, one sentence and the size.
await probe.wait(() => document.activeElement?.getAttribute("role") === "combobox", { timeout: 5000, label: "Go to File" });
probe.type(document.activeElement, "bin.dat");
await probe.wait(() => probe.qa('[role="option"]').some((el) => el.textContent.includes("bin.dat")), { timeout: 5000, label: "bin.dat found" });
probe.key("Enter", document.activeElement);
await probe.wait(() => probe.text(".ide-group .ide-blocked h3") === "二进制文件，不显示内容", { timeout: 10000, label: "binary note" });
return { note: probe.text(".ide-group .ide-blocked"), hostHidden: probe.q(".code-view-host")?.getAttribute("aria-hidden"), pass: true };
