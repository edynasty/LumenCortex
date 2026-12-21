// @screenshot project-switch-confirm
// @timeout 60000
// AC-A-14, LIFE-01: with a run in progress a project switch says the run keeps going and asks first; Cancel changes nothing.
probe.click(probe.qa('.tabstrip [role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer" });
probe.type(".new-thread textarea", "[slow] probe run during switch");
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
const session = await probe.wait(async () => (await probe.api.GetState()).sessions.find((s) => s.goal.startsWith("[slow] probe run during switch")), { timeout: 10000, label: "session" });
await probe.wait(async () => (await probe.api.GetState()).activeRuns.some((r) => r.sessionId === session.id), { timeout: 10000, label: "run active" });
const other = __PROJECT2__;
const openOther = async () => {
  probe.click(".project-button");
  const item = await probe.wait(() => probe.qa(".project-menu-item").find((el) => el.querySelector(".project-menu-name")?.textContent.trim() === other.split("/").pop()), { label: "second project in the menu" });
  probe.click(item);
};
const dialog = () => probe.qa('.dialog[role="dialog"]').find((el) => el.getAttribute("data-state") !== "closed");
await openOther();
await probe.wait(dialog, { label: "confirmation" });
await probe.settle();
const title = dialog().querySelector(".dialog-title").textContent.trim();
const buttons = Array.from(dialog().querySelectorAll(".btn")).map((el) => el.textContent.trim());
window.__probeSwitch = { title, buttons, sessionId: session.id };
const stopWording = /停止|stop/i.test([title, ...buttons].join(" "));
return { title, buttons, stopWording, pass: /1/.test(title) && buttons.length === 2 && !stopWording };
