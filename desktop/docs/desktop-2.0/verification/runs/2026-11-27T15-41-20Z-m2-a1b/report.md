# UI probe report: m2-a1b

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"9f43d04b19a1d99b7d2075eca3560f1591969cbd-dirty","commitSource":"ldflags","builtAt":"2026-11-27T15:41:00Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T15-41-20-666Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-sessions | ok | 1315 | - | - |  |
| 03-selected | ok | 1210 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7794 /tmp/lcx-ui-probe/2026-11-27T15-41-20-666Z/artifacts/03-sessions-batch-selected.png | /tmp/lcx-ui-probe/2026-11-27T15-41-20-666Z/artifacts/03-sessions-batch-selected.web.png |  |
| 04-pinned | ok | 102 | - | - |  |
| 05-escaped | ok | 1214 | - | - |  |
| 06-reselected | ok | 1213 | - | - |  |
| 07-archived | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7794 /tmp/lcx-ui-probe/2026-11-27T15-41-20-666Z/artifacts/07-sessions-batch-archived.png | /tmp/lcx-ui-probe/2026-11-27T15-41-20-666Z/artifacts/07-sessions-batch-archived.web.png |  |
| 08-undone | ok | 306 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7794 /tmp/lcx-ui-probe/2026-11-27T15-41-20-666Z/artifacts/08-sessions-batch-undone.png | /tmp/lcx-ui-probe/2026-11-27T15-41-20-666Z/artifacts/08-sessions-batch-undone.web.png |  |
| 09-field-select-all | ok | 102 | - | - |  |
