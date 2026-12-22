# UI probe report: m2-a1b

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"d863c3f490b5859d6d736b920aa89dcd88a430b0-dirty","commitSource":"ldflags","builtAt":"2026-11-27T17:23:11Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T17-28-17-841Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 211 | - | - |  |
| 02-sessions | ok | 1215 | - | - |  |
| 03-selected | ok | 1110 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8195 /tmp/lcx-ui-probe/2026-11-27T17-28-17-841Z/artifacts/03-sessions-batch-selected.png | /tmp/lcx-ui-probe/2026-11-27T17-28-17-841Z/artifacts/03-sessions-batch-selected.web.png |  |
| 04-pinned | ok | 101 | - | - |  |
| 05-escaped | ok | 1115 | - | - |  |
| 06-reselected | ok | 1219 | - | - |  |
| 07-archived | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8195 /tmp/lcx-ui-probe/2026-11-27T17-28-17-841Z/artifacts/07-sessions-batch-archived.png | /tmp/lcx-ui-probe/2026-11-27T17-28-17-841Z/artifacts/07-sessions-batch-archived.web.png |  |
| 08-undone | ok | 810 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8195 /tmp/lcx-ui-probe/2026-11-27T17-28-17-841Z/artifacts/08-sessions-batch-undone.png | /tmp/lcx-ui-probe/2026-11-27T17-28-17-841Z/artifacts/08-sessions-batch-undone.web.png |  |
| 09-field-select-all | ok | 102 | - | - |  |
