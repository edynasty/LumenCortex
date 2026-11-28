// @timeout 60000
// The Run and Debug "Agents" part (DESIGN §3.13) over a real Hub. In Agents, a new conversation's first
// task ("[tool]": one read_file call) runs to its end; on its Timeline a pause point "before a tool call,
// only read_file" is added (saved on this machine until the next run carries it, D4-1).
const api = probe.api;
probe.click('.mode-switch [role="radio"][data-mode="agents"]');
await probe.wait(() => probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode === "agents", { label: "Agents in front" });
probe.key("Meta+n");
await probe.wait(() => probe.exists(".new-thread textarea"), { timeout: 10000, label: "new conversation composer" });
probe.type(".new-thread textarea", "[tool] probe agent part");
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
const session = await probe.wait(async () => (await api.GetState()).sessions.find((s) => s.goal?.startsWith("[tool] probe agent part")), { timeout: 10000, label: "session" });
localStorage.setItem("lcx-probe-m4d2", JSON.stringify({ ...JSON.parse(localStorage.getItem("lcx-probe-m4d2")), held: session.id }));
await probe.wait(async () => !(await api.GetState()).activeRuns.some((r) => r.sessionId === session.id) && (await api.GetSession(session.id)).status !== "running", { timeout: 30000, label: "first run finished" });
await probe.wait(() => probe.tabs().some((t) => t.selected && t.title.startsWith("[tool] probe agent part")), { label: "thread in front" });
probe.click(probe.q('[role="radio"][aria-label="Timeline"]'));
const detail = () => probe.q('.timeline section.tl-detail[aria-label="Details"]');
const points = () => detail()?.querySelector("details.dbg-points");
await probe.wait(() => points(), { timeout: 10000, label: "pause points section" });
if (!points().open) probe.click(points().querySelector("summary"));
await probe.wait(() => points().open, { label: "section open" });
const toolInput = [...points().querySelectorAll(".dbg-point-add label")].find((el) => el.textContent.startsWith("Tool name"))?.querySelector("input");
probe.type(toolInput, "read_file");
probe.click([...points().querySelectorAll("button")].find((el) => el.textContent.trim() === "Add"));
const box = () => [...points().querySelectorAll(".dbg-check")].find((el) => el.textContent.includes("read_file"))?.querySelector("input");
await probe.wait(() => box()?.checked, { label: "point listed" });
return { session: session.id, point: box().closest(".dbg-check").textContent, pass: true };
