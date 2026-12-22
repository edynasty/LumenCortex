// @screenshot after-restart
// @timeout 30000
// AC-D-12, second half. After the restart the session's Timeline lists both saved points as they were
// (read_file off, before delivery on), "下一轮开始时暂停" off, and no pause bar: nothing is live.
const api = probe.api;
const { session } = JSON.parse(localStorage.getItem("lcx-probe-m4d1"));
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
const tab = () => probe.qa('[role="tab"]').find((el) => (el.getAttribute("aria-label") || "").startsWith("[tool] probe debug"));
if (tab()) {
  probe.click(tab());
} else {
  const row = probe.qa(".thread-row").find((el) => (el.getAttribute("aria-label") || "").startsWith("[tool] probe debug"));
  probe.click(row);
}
await probe.wait(() => probe.tabs().some((t) => t.selected && t.title.startsWith("[tool] probe debug")), { timeout: 10000, label: "thread in front" });
const radio = () => probe.q('[role="radio"][aria-label="时间线"]');
await probe.wait(() => radio(), { label: "view segment" });
if (radio().getAttribute("aria-checked") !== "true") probe.click(radio());
const points = () => probe.q(".timeline section.tl-detail details.dbg-points");
await probe.wait(() => points()?.querySelectorAll(".dbg-check").length === 2, { timeout: 10000, label: "saved points listed" });
await probe.settle();
const listed = [...points().querySelectorAll(".dbg-check")].map((el) => ({ text: el.textContent, on: el.querySelector("input").checked }));
const next = probe.q(".timeline section.tl-detail .dbg-next input")?.checked;
const agent = (await api.GetHubView(session)).agents.find((a) => a.sessionId === session);
// Core sends Go's zero time as the start of an agent that is not running; the detail writes "—".
const started = [...probe.qa(".timeline section.tl-detail .tl-facts dt")].find((el) => el.textContent === "启动于")?.nextElementSibling?.textContent;
return {
  listed, next, open: points().open, bar: probe.exists('.timeline [role="group"][aria-label="Agent 停住的位置"]'), live: agent?.live,
  startedAt: agent?.startedAt, started,
  pass: JSON.stringify(listed) === JSON.stringify([{ text: "每次工具调用之前 · 仅 read_file", on: false }, { text: "每次交付之前", on: true }])
    && next === false && points().open && !probe.exists('.timeline [role="group"][aria-label="Agent 停住的位置"]') && agent?.live === false
    && started === "—",
};
