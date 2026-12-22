// V8 marker: wall clock + page timings at the end of the run, for correlation with the external
// WebContent RSS sampler. (RSS itself is sampled from bash by the run command.)
window.__lcProbe.setHud(false);
await probe.settle();
const state = window.__lcProbe.state();
const memory = await window.__lcProbe.memorySnapshot("after-ledger");
return { state, memory, wallClock: Date.now() };
