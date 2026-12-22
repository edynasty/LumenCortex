# UI probe report: m3-panel

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:35:51Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-44-26-252Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-to-ide | ok | 204 | - | - |  |
| 03-panel-send | ok | 202 | - | - |  |
| 04-agents-while-running | ok | 104 | - | - |  |
| 05-panel-completes | ok | 11497 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9307 /tmp/lcx-ui-probe/2026-11-28T04-44-26-252Z/artifacts/05-panel-done-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-44-26-252Z/artifacts/05-panel-done-dark-1440.web.png |  |
| 06-agents-idle | ok | 203 | - | - |  |
| 07-round-trip | ok | 203 | - | - |  |
| 08-terminal | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9307 /tmp/lcx-ui-probe/2026-11-28T04-44-26-252Z/artifacts/08-panel-terminal-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-44-26-252Z/artifacts/08-panel-terminal-dark-1440.web.png |  |
| 09-ask | ok | 102 | - | - |  |
| 10-closed | ok | 204 | - | - |  |
| 11-reopened | ok | 516 | - | - |  |
| 12-drawer | ok | 206 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9307 /tmp/lcx-ui-probe/2026-11-28T04-44-26-252Z/artifacts/12-panel-drawer-dark-900.png | /tmp/lcx-ui-probe/2026-11-28T04-44-26-252Z/artifacts/12-panel-drawer-dark-900.web.png |  |
| 13-before-restart | ok | 912 | - | - |  |
| 14-after-restart | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9309 /tmp/lcx-ui-probe/2026-11-28T04-44-26-252Z/artifacts/14-panel-restart-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-44-26-252Z/artifacts/14-panel-restart-dark-1440.web.png |  |
