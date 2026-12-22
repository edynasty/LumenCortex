// @screenshot d2-agents-part-1440
// @timeout 60000
// A follow-up "[tool]" from the conversation: Core holds the run before the read_file call. In the IDE,
// Run and Debug's "Agents" part lists that Agent with where it stopped, in the timeline's words; before
// the hold the part was not there.
const api = probe.api;
const { held } = JSON.parse(localStorage.getItem("lcx-probe-m4d2"));
const d = window.__d2;
probe.click(probe.q('[role="radio"][aria-label="Conversation"]'));
await probe.wait(() => probe.exists(".composer-dock textarea"), { label: "thread composer" });
probe.type(".composer-dock textarea", "[tool] probe agent part held");
await probe.wait(() => !probe.q(".composer-dock .send-btn").disabled, { label: "send enabled" });
probe.click(".composer-dock .send-btn");
const hubAgent = async () => (await api.GetHubView(held)).agents.find((a) => a.sessionId === held);
await probe.wait(async () => { const a = await hubAgent(); return a?.live && a.state === "paused" && a.boundary?.event === "BeforeToolCall"; }, { timeout: 20000, label: "Core holds the run before the tool call" });
probe.click('.mode-switch [role="radio"][data-mode="ide"]');
await probe.wait(() => probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode === "ide", { label: "IDE in front" });
const part = () => d.section("Agents");
await probe.wait(() => part()?.querySelector(".rd-agent"), { timeout: 10000, label: "Agents part row" });
part().scrollIntoView({ block: "nearest" });
await probe.settle();
const rows = [...part().querySelectorAll(".rd-agent")].map((r) => ({ name: r.querySelector(".rd-agent-name")?.textContent ?? "", where: r.querySelector(".rd-agent-where")?.textContent ?? "" }));
const last = probe.qa(".rd-view .rd-section").at(-1) === part();
return { rows, last, pass: rows.length === 1 && rows[0].where.includes("read_file") && last };
