// @screenshot after-restart
// @timeout 30000
// After the restart B is in front and the inspector is still pinned to A, read again from Core. The link
// brings A forward (nothing left to open: the title is plain text); the pin, pressed again, unpins; with
// B forward again the strip names B, untinted, and the composer's settings are back.
const api = probe.api;
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
const sessions = (await api.GetState()).sessions;
const a = sessions.find((session) => session.goal === "Alpha pinned worktree")?.id;
const front = () => probe.tabs().find((tab) => tab.selected)?.title ?? "";
await probe.wait(() => front().startsWith("Bravo"), { timeout: 10000, label: "B in front after the restart" });
if (!document.querySelector(".lc-window").classList.contains("has-inspector")) probe.key("Meta+i", document.body);
await probe.wait(() => probe.exists("button.inspector-subject-title"), { timeout: 10000, label: "pinned to A after the restart" });
await probe.settle();
const restored = { strip: probe.q(".inspector-subject").textContent, pressed: probe.q(".inspector-subject .icon-btn").getAttribute("aria-pressed") };

probe.click("button.inspector-subject-title");
await probe.wait(() => front().startsWith("Alpha"), { timeout: 5000, label: "the link brings A forward" });
const onA = { link: probe.exists("button.inspector-subject-title"), tag: probe.text(".inspector-subject-tag") };

probe.click(".inspector-subject .icon-btn");
await probe.wait(() => probe.q(".inspector-subject .icon-btn")?.getAttribute("aria-pressed") === "false", { label: "unpinned" });
const row = probe.qa(".thread-row").find((el) => (el.getAttribute("aria-label") || "").startsWith("Bravo in front"));
probe.click(row);
await probe.wait(() => front().startsWith("Bravo") && probe.q(".inspector-subject")?.textContent === "Bravo in front", { timeout: 5000, label: "the panel follows B" });
// The inspector's pane is a window preference that starts on Task after a restart; the settings are on Run.
probe.click(probe.qa('.inspector-head [role="radio"]').find((el) => el.textContent.trim() === "运行"));
await probe.wait(() => probe.exists(".inspector .shell-form"), { label: "Run pane" });
const settingsBack = probe.exists('.inspector input[type="number"]') && !probe.qa(".inspector .tp-pane-muted").some((el) => el.textContent.startsWith("面板钉在另一个会话上"));
await probe.sleep(700);
const pins = probe.ls("lcx-workbench:v2:").map((key) => JSON.parse(localStorage.getItem(key) || "null")?.agents?.inspectorPin);
await probe.settle();
return {
  a, restored, onA, settingsBack, pins,
  pass: restored.strip === "已钉住Alpha pinned worktree" && restored.pressed === "true" && !onA.link && onA.tag === "已钉住"
    && settingsBack && !probe.exists(".inspector-subject-tag") && pins.every((pin) => pin === ""),
};
