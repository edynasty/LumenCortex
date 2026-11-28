// @timeout 30000
// AC-D-02, second half: "继续" pressed again goes through at the re-read revision; the run completes and
// the bar goes.
const api = probe.api;
const { session } = JSON.parse(localStorage.getItem("lcx-probe-m4d1"));
const bar = () => probe.q('.timeline section.tl-detail [role="group"][aria-label="Agent 停住的位置"]');
const continueButton = [...bar().querySelectorAll("button")].find((el) => el.textContent.trim() === "继续");
probe.click(continueButton);
await probe.wait(async () => !(await api.GetState()).activeRuns.some((r) => r.sessionId === session) && (await api.GetSession(session)).status !== "running", { timeout: 20000, label: "run completed" });
await probe.wait(() => !bar(), { timeout: 5000, label: "bar gone" });
const status = (await api.GetSession(session)).status;
return { status, pass: status === "completed" };
