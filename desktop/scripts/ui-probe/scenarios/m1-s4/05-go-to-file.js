// @screenshot go-to-file
// The real ⌘P opened the same overlay as Go to File, its field empty (no prefix: files are what it
// searches). A file name finds the fixture's src/lib/util.ts through Core's FindFiles. Then a real Return.
const [key] = __NATIVE__;
await probe.wait(() => probe.exists(".palette .palette-input input"), { timeout: 5000, label: "Go to File" });
const field = probe.q(".palette .palette-input input");
const title = field.getAttribute("aria-label");
const empty = field.value === "";
const focused = document.activeElement === field;
probe.type(field, "util");
await probe.wait(() => probe.qa('.palette [role="option"]').some((el) => /util\.ts/.test(el.textContent)), { timeout: 5000, label: "util.ts from FindFiles" });
await probe.settle();
const rows = probe.qa('.palette [role="option"]').map((el) => ({
  label: el.querySelector(".palette-label")?.textContent.trim(), detail: el.querySelector(".palette-detail")?.textContent.trim(),
}));
const first = rows[0];
return {
  key, title, empty, focused, rows,
  native: [{ action: "key", key: "return" }],
  pass: /转到文件|Go to File/.test(title || "") && empty && focused && first?.label === "util.ts" && first?.detail === "src/lib",
};
