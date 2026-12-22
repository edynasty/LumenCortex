// @screenshot s3-ide-scm-dark-1440
// Source Control shows the fixture checkout's real status from Core (src/app.ts modified, scratch.txt
// untracked) and opening src/app.ts shows its real diff. Then the bottom panel with a real ⌘J (View menu).
const [click, key] = __NATIVE__;
await probe.wait(() => probe.exists(".ide-scm-section .ide-scm-row"), { timeout: 5000, label: "Source Control" });
const rows = probe.qa(".ide-scm-row").map((el) => ({
  path: el.querySelector("[title]")?.getAttribute("title"),
  tone: [...el.classList].filter((name) => name.startsWith("is-")).join(" "),
}));
probe.click(probe.qa(".ide-scm-row [title]").find((el) => el.getAttribute("title") === "src/app.ts"));
await probe.wait(() => (probe.text(".ide-group") ?? "").includes("probe changed"), { timeout: 5000, label: "diff of src/app.ts" });
await probe.settle();
const badge = probe.text('.rail-btn.is-active .rail-badge');
return {
  click, key, rows, badge,
  native: [{ action: "key", key: "j", modifiers: ["cmd"] }],
  pass: rows.some((row) => row.path === "src/app.ts") && rows.some((row) => row.path === "scratch.txt"),
};
