# UI probe report: m2-a3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"d863c3f490b5859d6d736b920aa89dcd88a430b0-dirty","commitSource":"ldflags","builtAt":"2026-11-27T17:23:11Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T17-29-07-186Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-gated-session | ok | 204 | - | - |  |
| 03-board-gate | ok | 407 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8211 /tmp/lcx-ui-probe/2026-11-27T17-29-07-186Z/artifacts/03-board-gate.png | /tmp/lcx-ui-probe/2026-11-27T17-29-07-186Z/artifacts/03-board-gate.web.png |  |
| 04-ide-badge | ok | 305 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8211 /tmp/lcx-ui-probe/2026-11-27T17-29-07-186Z/artifacts/04-ide-badge.png | /tmp/lcx-ui-probe/2026-11-27T17-29-07-186Z/artifacts/04-ide-badge.web.png |  |
| 05-inbox-open | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8211 /tmp/lcx-ui-probe/2026-11-27T17-29-07-186Z/artifacts/05-inbox-open.png | /tmp/lcx-ui-probe/2026-11-27T17-29-07-186Z/artifacts/05-inbox-open.web.png |  |
| 06-approved | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8211 /tmp/lcx-ui-probe/2026-11-27T17-29-07-186Z/artifacts/06-inbox-approved.png | /tmp/lcx-ui-probe/2026-11-27T17-29-07-186Z/artifacts/06-inbox-approved.web.png |  |
| 07-agents-agree | ok | 403 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8211 /tmp/lcx-ui-probe/2026-11-27T17-29-07-186Z/artifacts/07-agents-after.png | /tmp/lcx-ui-probe/2026-11-27T17-29-07-186Z/artifacts/07-agents-after.web.png |  |
