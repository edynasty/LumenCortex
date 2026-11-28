// @timeout 60000
// "Allow Debugging" with both extra permissions left off (attach; evaluation with side effects). Core's
// state for the conversation turns granted and the launch form appears, the lldb adapter chosen. Then
// src/main.c opens from the Explorer, and a real click in the editor's glyph margin on line 13 (after one
// on the title row's drag zone: the probe window is not active, a first click only activates it) is the
// breakpoint the next step checks.
const api = probe.api;
const d = window.__d2;
const allow = () => d.buttonIn(probe.q(".rd-view .rd-grant"), (t) => t === "Allow Debugging");
const extras = probe.qa(".rd-view .rd-grant .rd-check input").map((input) => input.checked);
probe.click(allow());
await probe.wait(() => probe.exists(".rd-view .rd-launch"), { timeout: 10000, label: "launch form" });
const granted = (await d.debugState()).grant;
// The form offers the first available debugger (delve here: this Mac has it too); lldb is chosen.
const trigger = () => probe.q(".rd-view .rd-launch .desktop-select-trigger");
const offered = trigger()?.textContent.trim() ?? null;
probe.click(trigger());
const lldbOption = () => probe.qa('.desktop-select-popover [role="option"]').find((o) => o.querySelector(".desktop-select-option-title")?.textContent.trim().startsWith("lldb"));
await probe.wait(lldbOption, { timeout: 5000, label: "lldb option" });
probe.click(lldbOption());
await probe.wait(() => trigger()?.textContent.trim().startsWith("lldb"), { timeout: 5000, label: "lldb chosen" });
const adapter = trigger().textContent.trim();

probe.click(probe.qa(".rail .rail-btn").find((b) => b.getAttribute("aria-label")?.startsWith("Explorer")));
const item = (name) => probe.qa('[role="treeitem"]').find((el) => el.querySelector(".ide-tree-name")?.textContent === name);
await probe.wait(() => item("src"), { timeout: 10000, label: "src row" });
if (!item("main.c")) probe.click(item("src"));
await probe.wait(() => item("main.c"), { timeout: 10000, label: "main.c row" });
probe.click(item("main.c"));
item("main.c").dispatchEvent(new MouseEvent("dblclick", { bubbles: true, cancelable: true, view: window }));
await probe.wait(() => [...(d.code()?.querySelectorAll(".view-line") ?? [])].some((l) => l.textContent.replace(/\u00a0/g, " ").includes("int main")), { timeout: 45000, label: "main.c text" });
await probe.wait(() => d.lineNumber(13), { timeout: 5000, label: "line 13" });
await probe.settle();
const margin = d.code().querySelector(".glyph-margin").getBoundingClientRect();
const number = d.lineNumber(13).getBoundingClientRect();
const point = { x: Math.round(margin.left + margin.width / 2), y: Math.round(number.top + number.height / 2) };
const drag = probe.titleRow().drag;
return {
  extras, granted, offered, adapter, point, drag,
  native: [{ action: "click", x: drag.x, y: drag.y }, { action: "click", x: point.x, y: point.y }],
  pass: extras.every((on) => on === false) && granted.enabled === true && granted.allowAttach === false && granted.allowEvaluate === false && Boolean(adapter?.startsWith("lldb")),
};
