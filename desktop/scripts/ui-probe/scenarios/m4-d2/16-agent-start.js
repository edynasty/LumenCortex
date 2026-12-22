// @screenshot d2-agent-controls-1440
// @timeout 60000
// AC-D-08, first half. Core gives a run the debug tools only with Full access in a trusted project
// (runtime/dap_tools.go debugTools; the grant card says so, M4-L15), so first, as a user would: Settings
// (the activity bar's gear, an editor tab in the IDE) > Workspace trust > Trust this project, the tab
// closed again; the Agent panel's access picker set to Full access. Then a message to the debug
// conversation has the local fake model call debug_start (lldb, build/app, "30"), then hold its next
// call (debug_continue with the epoch debug_start returned) until the runner releases it. Core's new
// session is the Agent's: the view says "Controlled by the Agent", explains it, and offers Take Over;
// the step buttons are off.
const api = probe.api;
const d = window.__d2;
const { conversation } = JSON.parse(localStorage.getItem("lcx-probe-m4d2"));
probe.click(probe.qa(".rail .rail-btn").find((b) => b.getAttribute("aria-label") === "Settings"));
await probe.wait(() => probe.exists(".settings-page"), { timeout: 10000, label: "settings editor" });
probe.click(probe.qa(".settings-page .settings-nav-item").find((el) => el.textContent.trim().startsWith("Workspace trust")));
await probe.wait(() => probe.exists(".settings-page .trust-card"), { label: "trust pane" });
const trustButton = [...probe.q(".settings-page .trust-card").querySelectorAll("button")].find((b) => b.textContent.trim() === "Trust this project");
if (trustButton) probe.click(trustButton);
await probe.wait(() => probe.exists(".settings-page .trust-card.is-trusted"), { timeout: 10000, label: "project trusted" });
const trusted = (await api.GetConfigState()).trusted;
const settingsTab = () => probe.qa(".ide-tabs .ide-tab").find((t) => t.querySelector(".ide-tab-title")?.textContent.trim() === "Settings");
probe.click(settingsTab().querySelector(".ide-tab-close"));
await probe.wait(() => !settingsTab(), { label: "settings tab closed" });
if (!probe.exists(".agent-panel")) probe.key("Meta+l");
await probe.wait(() => probe.exists(".agent-panel textarea"), { timeout: 10000, label: "Agent panel composer" });
const picker = () => probe.q('.agent-panel .composer-policy [aria-haspopup]') ?? probe.q(".agent-panel .composer-policy button");
probe.click(picker());
await probe.wait(() => probe.qa('[role="menu"] [role="menuitemradio"]').some((el) => el.textContent.startsWith("Full access")), { label: "access menu" });
probe.click(probe.qa('[role="menu"] [role="menuitemradio"]').find((el) => el.textContent.startsWith("Full access")));
await probe.wait(() => probe.exists(".agent-panel .composer-policy.is-full"), { label: "Full access chosen" });
const text = '[call debug_start {"adapter_id":"lldb","program":"build/app","args":["30"]}] [hold] [call debug_continue {"debug_id":"$debug_id","epoch":"$epoch","action":"configure","wait":false}]';
probe.type(".agent-panel textarea", text);
await probe.wait(() => !probe.q(".agent-panel .send-btn").disabled, { label: "send enabled" });
probe.click(".agent-panel .send-btn");
const agentSession = await probe.wait(async () => (await d.debugState()).sessions.find((s) => s.owner === "agent" && s.state !== "closed"), { timeout: 20000, label: "the Agent's debug session" });
const row = () => probe.qa(".rd-view .rd-session-row").find((r) => r.querySelector(".rd-session-name")?.textContent === "lldb" && !["Closed", "Ended", "Disconnected"].includes(r.querySelector(".rd-session-state")?.textContent));
await probe.wait(() => row(), { timeout: 10000, label: "the Agent's session row" });
if (row().getAttribute("aria-selected") !== "true") probe.click(row());
await probe.wait(() => d.owner() === "Controlled by the Agent", { timeout: 10000, label: "owner word" });
await probe.settle();
const controls = probe.qa(".rd-view .rd-controls button").map((b) => ({ label: b.getAttribute("aria-label") ?? b.textContent.trim(), disabled: b.disabled }));
const running = (await api.GetState()).activeRuns.some((r) => r.sessionId === conversation);
localStorage.setItem("lcx-probe-m4d2", JSON.stringify({ ...JSON.parse(localStorage.getItem("lcx-probe-m4d2")), agent: agentSession.id, agentEpoch: agentSession.epoch }));
return {
  agentSession: { id: agentSession.id, state: agentSession.state, owner: agentSession.owner, epoch: agentSession.epoch, runId: agentSession.runId },
  trusted, owner: d.owner(), status: d.status(), hint: probe.text(".rd-view .rd-session > .rd-hint"), controls, runAlive: running,
  pass: trusted === true && d.owner() === "Controlled by the Agent" && running && controls.some((c) => c.label === "Take Over" && !c.disabled)
    && controls.filter((c) => /^Step/.test(c.label)).every((c) => c.disabled),
};
