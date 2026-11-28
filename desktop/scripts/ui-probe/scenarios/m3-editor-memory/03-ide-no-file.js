// @timeout 30000
// IDE in front, Explorer listed, no file open, editor code not loaded: the baseline.
await probe.wait(() => probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode === "ide", { timeout: 5000, label: "IDE in front" });
await probe.wait(() => probe.qa('[role="treeitem"]').length > 0, { timeout: 10000, label: "explorer rows" });
await probe.settle();
const from = Date.now();
await probe.sleep(8000);
return { from, to: Date.now(), monacoEnvironment: typeof window.MonacoEnvironment, pass: typeof window.MonacoEnvironment === "undefined" };
