// @screenshot changes-line-review
// @timeout 30000
// DT-07 Batch 2 (INN-04) over the real Core: the delivery tail opens the session's Changes view; the
// fixture's one-line edit of src/app.ts ('probe' -> 'probe changed') marks only the changed words; a line
// number of the new side starts a note on that line in the instruction, which is not sent.
const visible = (el) => el.getClientRects().length > 0 && !el.closest("[hidden], [inert], [aria-hidden='true']");
const byText = (selector, text) => probe.qa(selector).filter(visible).find((el) => el.textContent.trim() === text);
await probe.wait(() => byText(".delivery-tail button", "查看变更与交付清单"), { timeout: 10000, label: "tail's Changes action" });
probe.click(byText(".delivery-tail button", "查看变更与交付清单"));
await probe.wait(() => probe.qa(".file-list .file-row").some((row) => row.textContent.includes("app.ts")), { timeout: 10000, label: "Core's changed files" });
probe.click(probe.qa(".file-list .file-row").find((row) => row.textContent.includes("app.ts")));
await probe.wait(() => probe.qa(".diff-line.k-add mark.diff-word").filter(visible).length > 0, { timeout: 10000, label: "word marks" });
await probe.settle();
const marks = probe.qa("mark.diff-word").filter(visible).map((mark) => ({ side: mark.closest(".k-add") ? "new" : mark.closest(".k-delete") ? "old" : "?", text: mark.textContent }));
const lineButtons = probe.qa(".diff-num-btn").filter(visible).map((button) => button.getAttribute("aria-label"));
const newLine = probe.qa(".diff-line.k-add .diff-num-btn").filter(visible)[0];
probe.click(newLine);
await probe.wait(() => (probe.q(".review-feedback textarea")?.value ?? "").includes("第 1 行"), { timeout: 5000, label: "line note" });
const instruction = probe.q(".review-feedback textarea").value;
const result = { marks, lineButtons, instruction, focused: document.activeElement === probe.q(".review-feedback textarea") };
// The old side has nothing removed but the closing quote's position, so its mark is empty and not drawn.
result.pass = marks.some((m) => m.side === "new" && m.text.trim() === "changed") && !marks.some((m) => m.side === "old" && m.text.includes("probe"))
  && lineButtons.includes("对第 1 行写审阅意见") && instruction.startsWith("第 1 行 `export const app = () => 'probe changed';`: ");
if (!result.pass) throw new Error(`INN-04 check failed: ${JSON.stringify(result)}`);
return result;
