// @screenshot s3-ide-terminal-dark-1440
// @timeout 40000
// ⌘J opened the IDE's bottom panel, started the window's one terminal (a login shell through the Go
// adapter) and put the keyboard in it. A line goes in as text input to xterm (the shell, PTY and output
// are real; the IME is not in this path) and its output is marked for the round trip. By now the "[fail]"
// run has failed with the IDE in front: Focus Pulse is on the Agents segment, arrived once. Then the
// Agents workspace comes back with a real ⌃⌘1.
const [key] = __NATIVE__;
await probe.wait(() => { const el = probe.q(".bottom-dock"); return Boolean(el) && !el.hidden; }, { timeout: 8000, label: "panel open" });
await probe.wait(() => probe.exists(".xterm textarea"), { timeout: 15000, label: "xterm" });
await probe.wait(() => (probe.text(".xterm-rows") ?? "").trim().length > 0, { timeout: 15000, label: "shell prompt" });
const helper = probe.q(".xterm textarea");
const focusInTerminal = document.activeElement === helper;
helper.dispatchEvent(new InputEvent("input", { data: "echo s3-$((6*7))\r", inputType: "insertText", bubbles: true }));
const outputRow = () => probe.qa(".xterm-rows > div").some((row) => row.textContent.trim() === "s3-42");
await probe.wait(outputRow, { timeout: 10000, label: "shell output" });
probe.q(".xterm").dataset.probe = "s3-shell";
const failed = await probe.wait(async () => (await probe.api.GetSession(window.__s3.failing)).status === "failed", { timeout: 15000, label: "the [fail] run failed" })
  .then(() => true).catch(() => false);
await probe.wait(() => probe.q('.mode-switch [data-mode="agents"] .mode-pulse'), { timeout: 5000, label: "pulse on the Agents segment" });
await probe.sleep(1200); // longer than the arrival mark, so any later change would be logged
await probe.settle();
const pulseLog = window.__s3.pulseLog.slice();
const labels = [...new Set(pulseLog.map((entry) => entry.label))];
const agentsLabel = probe.q('.mode-switch [data-mode="agents"]').getAttribute("aria-label");
const badge = probe.q('.mode-switch [data-mode="agents"] .mode-pulse');
return {
  key, focusInTerminal, starts: window.__s3.starts, failed, agentsLabel, badge: badge.className, badgeText: badge.textContent.trim(), pulseLog, labels,
  native: [{ action: "key", key: "1", modifiers: ["ctrl", "cmd"] }],
  pass: focusInTerminal && window.__s3.starts === 1 && failed && agentsLabel.includes("1 项待处理") && agentsLabel.includes("失败")
    && badge.classList.contains("is-failed") && !badge.classList.contains("is-fresh") && labels.length <= 2,
};
