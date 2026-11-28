// @timeout 30000
// AC-D-09, cancel and detach. Stop asks how; Cancel closes the dialog and the session is still paused
// (Core asked nothing). Stop again, "Detach, Keep Running": the session ends with Core's "detached"
// cleanup said in the view, which never claims the program still runs (M4-L13): whether the program
// lldb started survived the adapter is recorded by the runner (pid found after step 04), not required
// (DEBUG-DETACH-001).
const d = window.__d2;
const describe = (el) => { const r = el.getBoundingClientRect(); return { cls: el.className, label: el.getAttribute("aria-label") ?? "", w: Math.round(r.width), h: Math.round(r.height), text: el.textContent.trim().slice(0, 60) }; };
const dialog = () => probe.q('.modal-layer[data-state="open"] [role="dialog"]');
const ask = async () => {
  probe.click(".rd-view .rd-controls .rd-stop");
  await probe.wait(() => dialog(), { timeout: 5000, label: "stop dialog" });
  await probe.settle();
  return [...dialog().querySelectorAll("button")].map((b) => b.textContent.trim()).filter(Boolean);
};
const choices = await ask();
// Every dialog shown while Stop's is up (one expected; the OMP import sheet stays mounted, hidden).
const dialogs = probe.qa('[role="dialog"]').map(describe).filter((el) => el.w > 0 && el.h > 0);
const buttons = [...dialog().querySelectorAll("button")].map(describe);
probe.click([...dialog().querySelectorAll(".btn")].find((b) => b.textContent.trim() === "Cancel"));
await probe.wait(() => !dialog(), { timeout: 5000, label: "dialog closed" });
await probe.sleep(500);
const afterCancel = { status: d.status(), state: (await d.debugState()).sessions.find((s) => s.id === JSON.parse(localStorage.getItem("lcx-probe-m4d2")).first)?.state };
await ask();
probe.click([...dialog().querySelectorAll("button")].find((b) => b.textContent.trim().startsWith("Detach")));
const { first: id, firstPid } = JSON.parse(localStorage.getItem("lcx-probe-m4d2"));
// Core closes the session and may stop listing it at once.
await probe.wait(async () => { const s = (await d.debugState()).sessions.find((x) => x.id === id); return !s || s.state === "closed" || s.state === "terminated"; }, { timeout: 15000, label: "session ended" });
const notice = await probe.wait(() => probe.text(".rd-view .rd-callout.is-info span"), { timeout: 5000, label: "cleanup notice" });
const session = (await d.debugState()).sessions.find((x) => x.id === id) ?? null;
return {
  choices, dialogs, buttons, afterCancel, notice, session: session && { state: session.state }, targetPid: firstPid,
  host: [{ action: "alive", pid: firstPid }],
  pass: dialogs.length === 1 && Number.isInteger(firstPid) && choices.some((c) => c.startsWith("Terminate Program")) && choices.some((c) => c.startsWith("Detach")) && choices.includes("Cancel")
    && afterCancel.status === "Paused · breakpoint" && afterCancel.state === "stopped" && notice === "Detached; the debugger no longer controls the program. A program lldb started may have ended with it.",
};
