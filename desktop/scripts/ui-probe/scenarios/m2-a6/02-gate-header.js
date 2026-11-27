// @screenshot gate-header
// @timeout 30000
// A session started with a workflow whose only action carries a human gate (as m2-a3/02; `equals: true`
// for CORE-F-GATE-EQ): Core stops it in waiting_gate before any model request. Opened from the sidebar, the
// page header's status chip and the sidebar row both draw the gate glyph and write "等待确认" in the gate
// tone, from the same phase (DESIGN §2). The gate card's button names the inbox's action ("确认并继续") and
// the resolution chip says "未结案", not the running group's "进行中" (DESIGN §6).
const api = probe.api;
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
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
await api.ProbeStartWithWorkflow(session.id, JSON.stringify(workflow));
await probe.wait(async () => !(await api.GetState()).activeRuns.some((run) => run.sessionId === session.id), { timeout: 15000, label: "run released" });
const status = (await api.GetSession(session.id)).status;

const row = () => probe.qa(".thread-row").find((el) => (el.getAttribute("aria-label") || "").startsWith("Echo apply"));
await probe.wait(() => row() && row().querySelector(".thread-row-status")?.textContent === "等待确认", { timeout: 10000, label: "sidebar row at the gate" });
probe.click(row());
await probe.wait(() => probe.tabs().some((tab) => tab.selected && tab.title.startsWith("Echo apply")), { label: "session in front" });
await probe.wait(() => probe.exists(".status-pill .status-glyph"), { timeout: 5000, label: "header status" });
await probe.settle();

const pill = probe.q(".status-pill");
const word = pill.querySelector("span:last-child");
const rowStatus = row().querySelector(".thread-row-status");
const toneOf = (el) => [...el.classList].find((c) => c.startsWith("hint-") || c === "is-quiet");
const header = { glyph: [...pill.querySelector(".status-glyph").classList].find((c) => c.startsWith("is-")), word: word.textContent, tone: toneOf(word), colour: getComputedStyle(word).color };
const sidebar = { glyph: [...row().querySelector(".status-glyph").classList].find((c) => c.startsWith("is-")), word: rowStatus.textContent, tone: toneOf(rowStatus), colour: getComputedStyle(rowStatus).color };
const gateButton = probe.q('section[aria-label="需要确认"] button')?.textContent.trim();
const resolution = probe.q(".resolution-pill")?.textContent;
return {
  status, header, sidebar, gateButton, resolution,
  pass: status === "waiting_gate" && header.glyph === "is-gate" && header.word === "等待确认" && header.tone === "hint-gate"
    && sidebar.glyph === header.glyph && sidebar.word === header.word && sidebar.tone === header.tone && sidebar.colour === header.colour
    && gateButton === "确认并继续" && resolution === "未结案",
};
