// @screenshot pinned-b-in-front
// @timeout 30000
// The real click pinned the inspector to A. B is brought forward from the sidebar: the inspector stays on
// A (tinted strip, "已钉住", A's title as a link), leaves the composer's settings to B's composer, and a
// shell command typed in it runs through Core in A's worktree: the marker file is untracked in A's
// worktree and absent from the project checkout B runs in. The command's run event is A's, so it shows in
// the inspector's activity list although B is in front.
const [activate, click] = __NATIVE__;
const api = probe.api;
const { a, b } = window.__m2a4;
const MARKER = "m2a4-pinned-shell.txt";
const pin = () => probe.q(".inspector-subject .icon-btn");
await probe.wait(() => pin()?.getAttribute("aria-pressed") === "true", { timeout: 5000, label: "pinned by the real click" });
const pinnedOnA = { tag: probe.text(".inspector-subject-tag"), link: probe.exists("button.inspector-subject-title") };

const row = (goal) => probe.qa(".thread-row").find((el) => (el.getAttribute("aria-label") || "").startsWith(goal));
probe.click(row("Bravo in front"));
await probe.wait(() => probe.tabs().some((tab) => tab.selected && tab.title.startsWith("Bravo")), { label: "B in front" });
await probe.wait(() => probe.exists("button.inspector-subject-title"), { timeout: 5000, label: "link to A" });
const strip = probe.q(".inspector-subject").textContent;
const link = probe.q("button.inspector-subject-title").getAttribute("aria-label");
const settingsHidden = !probe.exists('.inspector [aria-label="模型"]') && !probe.exists('.inspector input[type="number"]');
const note = probe.qa(".inspector .tp-pane-muted").some((el) => el.textContent.startsWith("面板钉在另一个会话上"));

probe.type(".inspector .shell-form textarea", `touch ${MARKER}`);
await probe.wait(() => !probe.q(".inspector .shell-form button[type=submit]")?.disabled, { label: "run enabled" });
probe.click(".inspector .shell-form button[type=submit]");
const inA = await probe.wait(async () => (await api.SessionGitStatus(a)).files.some((file) => file.path === MARKER), { timeout: 10000, label: "marker in A's worktree" }).catch(() => false);
const inProject = (await api.GitStatus()).files.some((file) => file.path === MARKER);
await probe.wait(() => probe.qa(".inspector .milestone-item").some((el) => el.textContent.includes(MARKER)), { timeout: 5000, label: "A's shell event in the activity list" }).catch(() => false);
const activity = probe.qa(".inspector .milestone-item").map((el) => el.textContent).filter((text) => text.includes(MARKER));
await probe.settle();
return {
  activate, click, pinnedOnA, strip, link, settingsHidden, note,
  runtimeA: (await api.GetSessionRuntime(a)).path, runtimeB: (await api.GetSessionRuntime(b)).path,
  inA, inProject, activity,
  pass: pinnedOnA.tag === "已钉住" && !pinnedOnA.link && strip === "已钉住Alpha pinned worktree" && link === "打开 Alpha pinned worktree"
    && settingsHidden && note && inA === true && !inProject && activity.length > 0,
};
