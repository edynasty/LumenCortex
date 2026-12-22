# UI probe report: m3-panel

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"9f43d04b19a1d99b7d2075eca3560f1591969cbd-dirty","commitSource":"ldflags","builtAt":"2026-11-27T15:41:00Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T15-50-24-286Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-to-ide | ok | 202 | - | - |  |
| 03-panel-send | ok | 102 | - | - |  |
| 04-agents-while-running | ok | 102 | - | - |  |
| 05-panel-completes | ok | 11322 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7891 /tmp/lcx-ui-probe/2026-11-27T15-50-24-286Z/artifacts/05-panel-done-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T15-50-24-286Z/artifacts/05-panel-done-dark-1440.web.png |  |
| 06-agents-idle | ok | 202 | - | - |  |
| 07-round-trip | ok | 202 | - | - |  |
| 08-terminal | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7891 /tmp/lcx-ui-probe/2026-11-27T15-50-24-286Z/artifacts/08-panel-terminal-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T15-50-24-286Z/artifacts/08-panel-terminal-dark-1440.web.png |  |
| 09-ask | ok | 102 | - | - |  |
| 10-closed | ok | 303 | - | - |  |
| 11-reopened | ok | 507 | - | - |  |
| 12-drawer | ok | 303 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7891 /tmp/lcx-ui-probe/2026-11-27T15-50-24-286Z/artifacts/12-panel-drawer-dark-900.png | /tmp/lcx-ui-probe/2026-11-27T15-50-24-286Z/artifacts/12-panel-drawer-dark-900.web.png |  |
| 13-before-restart | ok | 909 | - | - |  |
| 14-after-restart | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7894 /tmp/lcx-ui-probe/2026-11-27T15-50-24-286Z/artifacts/14-panel-restart-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T15-50-24-286Z/artifacts/14-panel-restart-dark-1440.web.png |  |
