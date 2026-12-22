// Starts the lazy workbench against the probe fixture project. No native input: everything below runs
// through the page API and the real Wails bridge.
// @timeout 60000
// @screenshot vscode-probe-dark
const detail = await window.__lcProbe.start({ projectPath: __PROJECT__ });
const state = window.__lcProbe.state();
const workers = window.__lcProbe.workerRecords();
const errors = window.__lcProbe.errors();
await probe.settle();
return { detail, state, workers, errors };
