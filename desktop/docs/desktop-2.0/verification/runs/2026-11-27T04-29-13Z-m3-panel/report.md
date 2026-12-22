# UI probe report: m3-panel

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"be2a8477a4befa62e192e12ec1d73186b7ee8928-dirty","commitSource":"ldflags","builtAt":"2026-11-27T04:26:08Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T04-29-13-106Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-to-ide | ok | 202 | - | - |  |
| 03-panel-send | ok | 202 | - | - |  |
| 04-agents-while-running | ok | 102 | - | - |  |
| 05-panel-completes | ok | 11302 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5510 /tmp/lcx-ui-probe/2026-11-27T04-29-13-106Z/artifacts/05-panel-done-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T04-29-13-106Z/artifacts/05-panel-done-dark-1440.web.png |  |
| 06-agents-idle | ok | 201 | - | - |  |
| 07-round-trip | ok | 202 | - | - |  |
| 08-terminal | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5510 /tmp/lcx-ui-probe/2026-11-27T04-29-13-106Z/artifacts/08-panel-terminal-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T04-29-13-106Z/artifacts/08-panel-terminal-dark-1440.web.png |  |
| 09-ask | ok | 101 | - | - |  |
| 10-closed | ok | 202 | - | - |  |
| 11-reopened | ok | 505 | - | - |  |
| 12-drawer | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5510 /tmp/lcx-ui-probe/2026-11-27T04-29-13-106Z/artifacts/12-panel-drawer-dark-900.png | /tmp/lcx-ui-probe/2026-11-27T04-29-13-106Z/artifacts/12-panel-drawer-dark-900.web.png |  |
| 13-before-restart | ok | 808 | - | - |  |
| 14-after-restart | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5512 /tmp/lcx-ui-probe/2026-11-27T04-29-13-106Z/artifacts/14-panel-restart-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T04-29-13-106Z/artifacts/14-panel-restart-dark-1440.web.png |  |
