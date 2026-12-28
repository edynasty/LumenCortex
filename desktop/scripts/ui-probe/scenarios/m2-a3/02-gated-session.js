// @timeout 30000
// A session whose workflow's only action is complete from the start but carries a human gate. Started
// through the probe-only seam (as `lcx agent` with LCX_WORKFLOW seeds one), Core checks the gate before building
// the first request and stops in waiting_gate: no model request is made (the runner's fake-model.log has
// no line before step 06's approval).
// The gate states `equals: true` although that is the default: in Core v0.1.4 (and main b21049c) a human
// gate without `equals` is satisfied at once, because Validate's JSON clone turns the missing key into
// `"equals": null` (finding CORE-F-GATE-EQ, docs/desktop-2.0/module-2-agents/ACCEPTANCE.md).
const api = probe.api;
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tab"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
const workflow = {
  version: 1, id: "probe-gate", title: "Probe migration", entry: "apply",
  facts: { ready: true },
  actions: {
    apply: {
      title: "Apply migration", terminal: true,
      completeWhen: { fact: "ready", equals: true },
      gates: [{ id: "apply-0007", type: "human", title: "Apply migration 0007_session_tags", fact: "approved", equals: true }],
    },
  },
};
const session = await api.CreateSession("Echo apply the session tags migration");
const started = await api.ProbeStartWithWorkflow(session.id, JSON.stringify(workflow));
await probe.wait(async () => !(await api.GetState()).activeRuns.some((run) => run.sessionId === session.id), { timeout: 15000, label: "run released" });
const after = await api.GetSession(session.id);
const summary = await api.GetWorkflowSummary(session.id).catch((error) => ({ error: String(error), pendingGates: [] }));
window.__m2a3 = { id: session.id };
return {
  startedStatus: started?.status ?? null,
  status: after.status,
  summary,
  pass: after.status === "waiting_gate" && summary.pendingGates.length === 1 && summary.pendingGates[0].type === "human"
    && summary.pendingGates[0].id === "apply-0007",
};
