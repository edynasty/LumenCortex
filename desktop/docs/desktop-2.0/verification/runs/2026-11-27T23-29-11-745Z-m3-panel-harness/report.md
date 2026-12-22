# UI probe report: m3-panel

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-harness/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6ed5565b38ca210b4120ab59b2f932632c95c49a-dirty","commitSource":"ldflags","builtAt":"2026-11-27T23:27:56Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-b21049c-desktop-harness","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T23-29-11-745Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 104 | - | - |  |
| 02-to-ide | ok | 103 | - | - |  |
| 03-panel-send | ok | 203 | - | - |  |
| 04-agents-while-running | ok | 105 | - | - |  |
| 05-panel-completes | ok | 11372 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8389 /tmp/lcx-ui-probe/2026-11-27T23-29-11-745Z/artifacts/05-panel-done-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T23-29-11-745Z/artifacts/05-panel-done-dark-1440.web.png |  |
| 06-agents-idle | ok | 203 | - | - |  |
| 07-round-trip | ok | 203 | - | - |  |
| 08-terminal | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8389 /tmp/lcx-ui-probe/2026-11-27T23-29-11-745Z/artifacts/08-panel-terminal-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T23-29-11-745Z/artifacts/08-panel-terminal-dark-1440.web.png |  |
| 09-ask | ok | 102 | - | - |  |
| 10-closed | ok | 206 | - | - |  |
| 11-reopened | ok | 505 | - | - |  |
| 12-drawer | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8389 /tmp/lcx-ui-probe/2026-11-27T23-29-11-745Z/artifacts/12-panel-drawer-dark-900.png | /tmp/lcx-ui-probe/2026-11-27T23-29-11-745Z/artifacts/12-panel-drawer-dark-900.web.png |  |
| 13-before-restart | ok | 939 | - | - |  |
| 14-after-restart | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8391 /tmp/lcx-ui-probe/2026-11-27T23-29-11-745Z/artifacts/14-panel-restart-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T23-29-11-745Z/artifacts/14-panel-restart-dark-1440.web.png |  |
