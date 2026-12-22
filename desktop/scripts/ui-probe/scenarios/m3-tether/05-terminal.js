// @timeout 20000
// The terminal started in the checkout the IDE works on (A's worktree, from Core's record of A) and says so.
// Then real keystrokes into it: `touch tetherwt` and Return.
const { runtime } = window.__m3t;
await probe.wait(() => { const dock = probe.q(".bottom-dock"); return dock && !dock.hidden; }, { label: "panel area open" });
await probe.wait(() => probe.exists(".bottom-dock .xterm"), { timeout: 10000, label: "terminal" });
await probe.wait(() => Boolean(document.activeElement?.closest(".xterm")), { timeout: 5000, label: "terminal has the keyboard" });
await probe.wait(() => (probe.text(".terminal-head") || "").includes(runtime.branch), { timeout: 5000, label: "terminal names A's branch" });
const head = probe.text(".terminal-head");
const keys = [..."touch", "space", ..."tetherwt", "return"].map((key) => ({ action: "key", key }));
return { head, native: keys, pass: head.includes(runtime.branch) && !head.includes("≠ IDE") };
