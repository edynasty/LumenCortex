# UI probe report: m2-a1b

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"c1873513fb41b2b51fcd1a807cb9ed8d44579731-dirty","commitSource":"ldflags","builtAt":"2026-11-27T17:44:07Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T17-44-31-339Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-sessions | ok | 1336 | - | - |  |
| 03-selected | ok | 1109 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8233 /tmp/lcx-ui-probe/2026-11-27T17-44-31-339Z/artifacts/03-sessions-batch-selected.png | /tmp/lcx-ui-probe/2026-11-27T17-44-31-339Z/artifacts/03-sessions-batch-selected.web.png |  |
| 04-pinned | ok | 102 | - | - |  |
| 05-escaped | ok | 1111 | - | - |  |
| 06-reselected | ok | 1218 | - | - |  |
| 07-archived | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8233 /tmp/lcx-ui-probe/2026-11-27T17-44-31-339Z/artifacts/07-sessions-batch-archived.png | /tmp/lcx-ui-probe/2026-11-27T17-44-31-339Z/artifacts/07-sessions-batch-archived.web.png |  |
| 08-undone | ok | 812 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8233 /tmp/lcx-ui-probe/2026-11-27T17-44-31-339Z/artifacts/08-sessions-batch-undone.png | /tmp/lcx-ui-probe/2026-11-27T17-44-31-339Z/artifacts/08-sessions-batch-undone.web.png |  |
| 09-field-select-all | ok | 103 | - | - |  |
