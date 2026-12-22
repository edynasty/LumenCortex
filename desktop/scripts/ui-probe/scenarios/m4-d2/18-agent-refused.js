// @timeout 60000
// AC-D-08, refused. The Agent's debug_continue with its old epoch reached Core after the takeover and was
// refused ("debug control epoch is stale" in its tool result). The run then ends (the fake model's plain
// reply); Core closes the debug sessions a run started when that run ends, the taken-over one included
// (recorded as observed).
const api = probe.api;
const d = window.__d2;
const [release] = __HOST__;
const { conversation, agent } = JSON.parse(localStorage.getItem("lcx-probe-m4d2"));
await probe.wait(async () => !(await api.GetState()).activeRuns.some((r) => r.sessionId === conversation), { timeout: 40000, label: "the Agent's run ended" });
// session.toolOutputs: the tool rows of the newest 40 transcript rows (name, size and Core's closed
// diagnostics, the stale-epoch refusal among them); not the raw transcript.
const messages = await api.ProbeSessionToolOutputs(conversation, 40);
const tools = messages.filter((m) => m.role === "tool").map((m) => JSON.stringify(m.json).slice(0, 400));
const refused = tools.find((t) => t.includes("debug control epoch is stale")) ?? null;
await probe.sleep(500);
const session = (await d.debugState()).sessions.find((s) => s.id === agent);
return {
  release, tools, refused, session: session && { state: session.state, owner: session.owner, epoch: session.epoch }, status: d.status(),
  pass: release.ok === true && release.wasWaiting === true && refused !== null && tools.length === 2,
};
