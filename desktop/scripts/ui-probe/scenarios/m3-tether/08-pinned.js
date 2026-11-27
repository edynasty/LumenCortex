// @screenshot tether-pinned-project-1440
// @timeout 20000
// Pinned on the project checkout: the segment says so with a pin, the Explorer shows the project (no
// marker). The running shell did not move: its label keeps A's branch and is marked "≠ IDE". A new terminal
// starts in the project checkout and takes the keyboard; `touch tetherpj` and Return are typed into it
// through xterm's own input path (a synthetic `insertText` input event on its textarea).
//
// Not real keys here, on purpose: real keys need the app active (once the runner has deactivated it the
// window is not key and a key posted to the process reaches nothing), and while it is active they pass
// through the Mac's current input source. On the Owner's machine that is Pinyin: run 2026-11-27T17-10-10Z
// showed "投产 tetherpj" at the prompt (xterm took the IME's composition; Return only committed it).
// Real keys into a shell are step 05; this step is about where the new shell runs.
const { runtime } = window.__m3t;
const segment = () => probe.q(".command-center-checkout");
await probe.wait(() => (segment()?.getAttribute("aria-label") || "").endsWith("项目检出. 已固定"), { timeout: 5000, label: "pinned on the project" });
probe.click(probe.qa('.ide-view-head [aria-label="刷新"]')[0]);
await probe.wait(() => probe.qa('[role="treeitem"]').length > 0 && !probe.qa('[role="treeitem"] .ide-tree-name').some((el) => el.textContent === "tetherwt"), { timeout: 5000, label: "project tree" });
await probe.wait(() => (probe.text(".terminal-head") || "").includes("≠ IDE"), { timeout: 5000, label: "shell marked" });
await probe.settle();
const pinned = { label: segment().getAttribute("aria-label"), head: probe.text(".ide-view-head"), shell: probe.text(".terminal-head") };
probe.click('.terminal-head [aria-label="新建终端"]');
await probe.wait(() => (probe.text(".terminal-head") || "").includes("项目检出") && !(probe.text(".terminal-head") || "").includes("≠ IDE"), { timeout: 8000, label: "new shell in the project" });
await probe.wait(() => Boolean(document.activeElement?.closest(".xterm")), { timeout: 5000, label: "new terminal has the keyboard" });
const fresh = probe.text(".terminal-head");
const input = document.activeElement;
input.dispatchEvent(new InputEvent("input", { data: "touch tetherpj\r", inputType: "insertText", bubbles: true }));
return {
  pinned, fresh, typedInto: input.className,
  pass: pinned.shell.includes(runtime.branch) && pinned.shell.includes("≠ IDE") && fresh.includes("项目检出"),
};
