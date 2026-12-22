// V7: the provider-call ledger plus the Worker/fetch records, shown in the in-page HUD.
// @screenshot vscode-probe-ledger
window.__lcProbe.setHud(true);
await probe.settle();
const ledger = window.__lcProbe.ledger();
const errors = window.__lcProbe.errors();
const workers = window.__lcProbe.workerRecords();
const network = window.__lcProbe.networkRecords();
const bridgeCalls = ledger.filter((entry) => entry.source === "bridge").length;
const fixtureCalls = ledger.filter((entry) => String(entry.source).startsWith("fixture")).length;
return {
  ledgerCount: ledger.length,
  bridgeCalls,
  fixtureCalls,
  ledger,
  errors,
  workers,
  network,
  schemes: { location: location.protocol, userAgent: navigator.userAgent },
  nodeApis: { process: typeof window.process, require: typeof window.require },
};
