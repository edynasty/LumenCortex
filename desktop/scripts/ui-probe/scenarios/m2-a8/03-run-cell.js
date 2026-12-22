// @screenshot notebook-run
// @timeout 90000
// The Notebook view: the empty state's New creates a Python notebook in Core; a code cell added there runs
// `print(6 * 7)` on a real kernel. Core's document holds the cell's text, status and output, Core lists
// the live Python kernel, and the page shows the output and the kernel row.
const api = probe.api;
const stored = JSON.parse(localStorage.getItem("lcx-probe-m2a8"));
const session = stored.session;
probe.click(probe.q('.page-bar [role="radio"][aria-label="Notebook"]'));
await probe.wait(() => probe.exists(".notebook-view .nb-empty-actions"), { timeout: 10000, label: "empty state" });
probe.click(probe.qa(".notebook-view .nb-empty-actions button")[0]);
// The create dialog: the shown one (other dialogs of the window are mounted and hidden).
const shownIn = (dialog, selector) => Array.from(dialog.querySelectorAll(selector)).find((el) => el.getBoundingClientRect().width > 0);
const dialog = await probe.wait(() => probe.qa('[role="dialog"]').find((el) => shownIn(el, "input")), { label: "create dialog" });
probe.type(shownIn(dialog, "input"), "Probe");
probe.click(shownIn(dialog, ".desktop-select-trigger"));
const pythonOption = await probe.wait(() => probe.qa('[role="option"]').find((el) => el.textContent.trim() === "python"), { label: "python option" });
probe.click(pythonOption);
// React applies the choice after this turn; the create button reads it, so wait until the trigger shows it.
await probe.wait(() => shownIn(dialog, ".desktop-select-trigger")?.textContent.trim() === "python", { label: "python chosen" });
probe.click(Array.from(dialog.querySelectorAll("button")).find((el) => el.textContent.trim() === "创建"));
const created = await probe.wait(async () => (await api.ExecutionNotebooks(session))[0], { timeout: 10000, label: "notebook in Core" });
await probe.wait(() => probe.exists(".notebook-view .nb-add"), { label: "add row" });
probe.click(probe.qa(".notebook-view .nb-add button").find((el) => el.textContent.trim() === "添加单元格"));
await probe.wait(() => probe.qa(".notebook-view .nb-cell").length === 1, { timeout: 10000, label: "cell" });
probe.type(".notebook-view .nb-cell textarea", "print(6 * 7)");
await probe.wait(() => probe.exists(".notebook-view .nb-cell-dirty"), { label: "typed text applied" });
const cellLanguage = probe.q(".notebook-view .nb-cell .desktop-select-trigger")?.textContent.trim();
probe.click(probe.q(".notebook-view .nb-cell .nb-cell-actions button"));
// A failed wait reports what the page and Core hold, so the cause is in the report and not a guess.
const shownOutput = () => probe.q(".notebook-view .nb-cell-outputs")?.textContent ?? "";
try {
  await probe.wait(() => /\b42\b/.test(shownOutput()), { timeout: 60000, label: "output 42" });
} catch (err) {
  const now = await api.ExecutionNotebook(session, created.id).catch((e) => ({ error: String(e) }));
  return {
    pass: false, waited: String(err?.message ?? err), shownOutput: shownOutput(),
    page: probe.q(".notebook-view")?.innerText.slice(0, 1500),
    coreCell: now.document?.cells?.[0] ?? now, kernels: await api.ExecutionKernels(session).catch((e) => String(e)),
    runtimes: await api.ExecutionRuntimes().catch((e) => String(e)),
  };
}
await probe.wait(async () => (await api.ExecutionNotebook(session, created.id)).document.cells[0]?.metadata?.lc?.status === "ok", { timeout: 10000, label: "status ok in Core" });
const doc = await api.ExecutionNotebook(session, created.id);
const cell = doc.document.cells[0];
const kernels = await api.ExecutionKernels(session);
localStorage.setItem("lcx-probe-m2a8", JSON.stringify({ ...stored, notebook: created.id }));
// Resource Inspector follows the run without leaving the view: it lists the live Python kernel with
// the cell's usage, not "no kernel yet" (found in this probe before the fix, DESIGN §15.2).
const inspector = () => probe.q('.notebook-view section[aria-label="资源检查"]');
const inspectorFollowed = await probe.wait(() => /^python · /.test(inspector()?.querySelector("details > summary")?.textContent.trim() ?? ""), { timeout: 10000, label: "inspector follows the run" }).then(() => true, () => false);
await probe.settle();
return {
  notebook: { id: created.id, version: doc.version, defaultLanguage: doc.document.metadata?.lc?.defaultLanguage }, cellLanguage,
  cell: { source: cell.source, language: cell.metadata?.lc?.language, status: cell.metadata?.lc?.status, outputs: cell.outputs },
  kernels, kernelRow: probe.q(".notebook-view .nb-kernels")?.textContent ?? "",
  inspectorFollowed, inspector: inspector()?.innerText.slice(0, 600),
  pass: cell.source === "print(6 * 7)" && cell.metadata?.lc?.language === "python" && cell.metadata?.lc?.status === "ok"
    && JSON.stringify(cell.outputs).includes("42") && kernels.some((kernel) => kernel.language === "python" && kernel.alive)
    && inspectorFollowed,
};
