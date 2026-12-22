// @timeout 30000
// AC-D-08, take over. Take Over makes you the owner in Core (the epoch moves on); the step buttons follow
// Core's state. Then the runner releases the Agent's held debug_continue, which still carries the old
// epoch.
const d = window.__d2;
// The Agent's run started this session, so it can be handed back (M4-L16).
const handBack = () => Boolean(d.buttonIn(probe.q(".rd-view .rd-controls"), (t) => t === "Hand Back to Agent"));
const { agent, agentEpoch } = JSON.parse(localStorage.getItem("lcx-probe-m4d2"));
probe.click(d.buttonIn(probe.q(".rd-view .rd-controls"), (t) => t === "Take Over"));
const after = await probe.wait(async () => (await d.debugState()).sessions.find((s) => s.id === agent && s.owner === "human"), { timeout: 10000, label: "Core says you own it" });
await probe.wait(() => d.owner() === "Controlled by you", { timeout: 5000, label: "owner word" });
return {
  before: agentEpoch, after: { owner: after.owner, epoch: after.epoch, state: after.state }, owner: d.owner(),
  handBack: handBack(),
  host: [{ action: "release" }],
  pass: after.owner === "human" && after.epoch > agentEpoch && d.owner() === "Controlled by you" && handBack(),
};
