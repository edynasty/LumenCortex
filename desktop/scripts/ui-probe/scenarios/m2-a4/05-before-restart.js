// @restart
// The pin is kept with the project's tabs (store v2, `agents.inspectorPin`). The store saves 300 ms after
// the last change; then the app is quit and started again.
await probe.sleep(700);
const keys = probe.ls("lcx-workbench:");
const stored = keys.map((key) => JSON.parse(localStorage.getItem(key) || "null"));
const pins = stored.map((state) => state?.agents?.inspectorPin ?? null);
return { keys, pins, pass: pins.includes(window.__m2a4.a) };
