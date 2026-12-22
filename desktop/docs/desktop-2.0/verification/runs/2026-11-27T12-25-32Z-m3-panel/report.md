# UI probe report: m3-panel

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"56f218c19c2fae9f17959413ce15a1c54c88a36a","commitSource":"ldflags","builtAt":"2026-11-27T12:21:45Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T12-25-32-133Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-to-ide | ok | 102 | - | - |  |
| 03-panel-send | ok | 202 | - | - |  |
| 04-agents-while-running | ok | 104 | - | - |  |
| 05-panel-completes | ok | 11291 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7333 /tmp/lcx-ui-probe/2026-11-27T12-25-32-133Z/artifacts/05-panel-done-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T12-25-32-133Z/artifacts/05-panel-done-dark-1440.web.png |  |
| 06-agents-idle | ok | 202 | - | - |  |
| 07-round-trip | ok | 201 | - | - |  |
| 08-terminal | ok | 201 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7333 /tmp/lcx-ui-probe/2026-11-27T12-25-32-133Z/artifacts/08-panel-terminal-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T12-25-32-133Z/artifacts/08-panel-terminal-dark-1440.web.png |  |
| 09-ask | ok | 101 | - | - |  |
| 10-closed | ok | 202 | - | - |  |
| 11-reopened | ok | 505 | - | - |  |
| 12-drawer | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7333 /tmp/lcx-ui-probe/2026-11-27T12-25-32-133Z/artifacts/12-panel-drawer-dark-900.png | /tmp/lcx-ui-probe/2026-11-27T12-25-32-133Z/artifacts/12-panel-drawer-dark-900.web.png |  |
| 13-before-restart | ok | 913 | - | - |  |
| 14-after-restart | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7335 /tmp/lcx-ui-probe/2026-11-27T12-25-32-133Z/artifacts/14-panel-restart-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T12-25-32-133Z/artifacts/14-panel-restart-dark-1440.web.png |  |
