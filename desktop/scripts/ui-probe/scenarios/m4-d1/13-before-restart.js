// @restart
// @timeout 30000
// The held run is continued to its end; then the app is quit and started again with the same home.
const api = probe.api;
const { session } = JSON.parse(localStorage.getItem("lcx-probe-m4d1"));
const bar = () => probe.q('.timeline section.tl-detail [role="group"][aria-label="Agent 停住的位置"]');
probe.click([...bar().querySelectorAll("button")].find((el) => el.textContent.trim() === "继续"));
await probe.wait(async () => !(await api.GetState()).activeRuns.some((r) => r.sessionId === session) && (await api.GetSession(session)).status !== "running", { timeout: 20000, label: "run completed" });
await probe.sleep(700);
const saved = JSON.parse(localStorage.getItem("lcx-agent-debug") || "{}")[session];
return { status: (await api.GetSession(session)).status, saved, pass: (await api.GetSession(session)).status === "completed" && saved?.points?.length === 2 };
