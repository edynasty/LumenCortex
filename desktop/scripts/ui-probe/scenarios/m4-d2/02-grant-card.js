// @screenshot d2-grant-1440
// @timeout 60000
// AC-D-04. The IDE in front, Run and Debug opened from the activity bar. Core found lldb-dap (the
// project's configuration says "setting", the lldb adapter available with its version). The fresh project
// has no conversation, so the view offers "New Debug Conversation" and creates none by itself; pressed,
// it creates one and hangs debugging under it. Without the grant the view is the grant card: no launch
// form, no Start button, and Core's state for that conversation says not granted.
const api = probe.api;
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);

// Helpers for the steps after this one (the page is not reloaded again).
window.__d2 = {
  view: () => probe.q(".rd-view"),
  buttonIn: (root, test) => [...(root ?? document).querySelectorAll("button")].find((b) => test((b.getAttribute("aria-label") ?? b.textContent).trim())),
  section: (title) => probe.qa(".rd-view .rd-section").find((s) => s.querySelector(".rd-section-toggle > span")?.textContent === title),
  openSection: async (title) => {
    const s = window.__d2.section(title);
    if (s && !s.classList.contains("is-open")) probe.click(s.querySelector(".rd-section-toggle"));
    await probe.wait(() => window.__d2.section(title)?.classList.contains("is-open"), { label: `${title} open` });
    return window.__d2.section(title);
  },
  status: () => probe.text(".rd-view .rd-status-text"),
  owner: () => probe.text(".rd-view .rd-owner"),
  frames: () => probe.qa(".rd-view .rd-frame").map((f) => ({ name: f.querySelector(".rd-frame-name")?.textContent ?? "", where: f.querySelector(".rd-frame-where")?.textContent ?? "", selected: f.classList.contains("is-selected") })),
  vars: () => Object.fromEntries(probe.qa(".rd-view .rd-var").map((v) => [v.querySelector(".rd-var-name")?.textContent ?? "", v.querySelector(".rd-var-value")?.textContent ?? ""])),
  code: () => probe.q(".ide-editor-area .code-view-host"),
  // The editor line a glyph-margin decoration sits on, by its vertical centre against the line numbers.
  lineOf: (el) => {
    const r = el.getBoundingClientRect();
    const y = r.top + r.height / 2;
    const n = [...window.__d2.code().querySelectorAll(".line-numbers")].find((ln) => { const b = ln.getBoundingClientRect(); return y >= b.top && y < b.bottom; });
    return n ? Number(n.textContent) : null;
  },
  lineNumber: (line) => [...window.__d2.code().querySelectorAll(".line-numbers")].find((ln) => ln.textContent === String(line)),
  marks: () => (window.__d2.code() ? {
    breakpoints: [...window.__d2.code().querySelectorAll(".lc-bp:not(.is-hint)")].map((el) => ({ line: window.__d2.lineOf(el), cls: el.className })),
    top: [...window.__d2.code().querySelectorAll(".lc-frame.is-top")].map((el) => window.__d2.lineOf(el)),
    shaded: window.__d2.code().querySelectorAll(".lc-frame-line.is-top").length,
  } : { breakpoints: [], top: [], shaded: 0 }),
  conversation: async () => (await api.GetState()).sessions.find((s) => s.id === JSON.parse(localStorage.getItem("lcx-probe-m4d2") || "{}").conversation),
  debugState: async () => api.GetProgramDebugState(JSON.parse(localStorage.getItem("lcx-probe-m4d2")).conversation),
  // Waits for a step's stop: the status line and the call stack's top frame both say so.
  stopped: async (reason, frame, where, label) => {
    await probe.wait(() => window.__d2.status() === `Paused · ${reason}`, { timeout: 20000, label: `${label}: status` });
    await probe.wait(() => { const top = window.__d2.frames().find((f) => f.selected); return top && top.name.includes(frame) && top.where.endsWith(where); }, { timeout: 10000, label: `${label}: top frame` });
    await probe.wait(() => window.__d2.marks().top.length === 1, { timeout: 10000, label: `${label}: paused line in the editor` });
    await probe.settle();
    return { status: window.__d2.status(), frames: window.__d2.frames().slice(0, 3), vars: window.__d2.vars(), marks: window.__d2.marks(), tab: probe.q(".ide-tabs [role=\"tab\"][aria-selected=\"true\"]")?.textContent.trim() ?? null };
  },
};

const host = await api.GetProgramDebugHost();
probe.click('.mode-switch [role="radio"][data-mode="ide"]');
await probe.wait(() => probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode === "ide", { label: "IDE in front" });
const rail = () => probe.qa(".rail .rail-btn").find((b) => b.getAttribute("aria-label")?.startsWith("Run and Debug"));
probe.click(rail());
await probe.wait(() => window.__d2.view(), { label: "Run and Debug view" });
const sessionsBefore = (await api.GetState()).sessions.length;
const create = () => window.__d2.buttonIn(window.__d2.view(), (t) => t === "New Debug Conversation");
await probe.wait(create, { timeout: 10000, label: "New Debug Conversation" });
const noHost = probe.text(".rd-view .rd-note h3");
const sessionsWhileOffered = (await api.GetState()).sessions.length;
probe.click(create());
await probe.wait(() => probe.exists(".rd-view .rd-grant"), { timeout: 10000, label: "grant card" });
const state = await api.GetState();
const conversation = state.sessions.find((s) => !s.goal || s.goal === "Debug");
localStorage.setItem("lcx-probe-m4d2", JSON.stringify({ conversation: conversation?.id }));
const debugState = await api.GetProgramDebugState(conversation.id);
await probe.settle();
const lldb = (host.adapters ?? []).find((a) => a.id === "lldb");
return {
  source: host.source, discover: host.discover, lldb,
  noHost, sessionsBefore, sessionsWhileOffered, sessionsAfter: state.sessions.length,
  hostLine: probe.text(".rd-view .rd-host"), grantTitle: probe.text(".rd-view .rd-grant h3"), grantBody: probe.text(".rd-view .rd-grant p"),
  grant: debugState.grant, sessions: debugState.sessions ?? [],
  launchForm: probe.exists(".rd-view .rd-launch"),
  startButton: Boolean(window.__d2.buttonIn(window.__d2.view(), (t) => t.startsWith("Start"))),
  pass: host.source !== "" && lldb?.available === true && sessionsBefore === 0 && sessionsWhileOffered === 0 && state.sessions.length === 1
    && debugState.grant.enabled === false && !probe.exists(".rd-view .rd-launch")
    && !window.__d2.buttonIn(window.__d2.view(), (t) => t.startsWith("Start")),
};
