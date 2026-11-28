// @timeout 60000
// Choosing the row brings Agents forward on that conversation, Timeline in front, with the pause bar.
// Continue there (a Hub command) lets the run finish; back in the IDE the "Agents" part has gone.
const api = probe.api;
const { held } = JSON.parse(localStorage.getItem("lcx-probe-m4d2"));
const d = window.__d2;
probe.click(d.section("Agents").querySelector(".rd-agent"));
await probe.wait(() => probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode === "agents", { timeout: 5000, label: "Agents in front" });
const bar = () => probe.q('.timeline section.tl-detail [role="group"][aria-label="Where the agent stopped"]');
await probe.wait(() => bar(), { timeout: 10000, label: "pause bar on the timeline" });
const tab = probe.tabs().find((t) => t.selected)?.title ?? null;
probe.click([...bar().querySelectorAll("button")].find((el) => el.textContent.trim() === "Continue"));
await probe.wait(async () => !(await api.GetState()).activeRuns.some((r) => r.sessionId === held) && (await api.GetSession(held)).status !== "running", { timeout: 20000, label: "run completed" });
probe.click('.mode-switch [role="radio"][data-mode="ide"]');
await probe.wait(() => probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode === "ide", { label: "IDE in front" });
await probe.wait(() => !d.section("Agents"), { timeout: 10000, label: "Agents part gone" });
return { tab, status: (await api.GetSession(held)).status, pass: Boolean(tab?.startsWith("[tool] probe agent part")) && (await api.GetSession(held)).status === "completed" };
