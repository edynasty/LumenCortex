# UI probe report: m2-a3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"bb868e7096fc67d6419908fedbcc8c95e37246d3-dirty","commitSource":"ldflags","builtAt":"2026-11-27T13:03:08Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T13-09-50-717Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-gated-session | ok | 102 | - | - |  |
| 03-board-gate | ok | 303 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7483 /tmp/lcx-ui-probe/2026-11-27T13-09-50-717Z/artifacts/03-board-gate.png | /tmp/lcx-ui-probe/2026-11-27T13-09-50-717Z/artifacts/03-board-gate.web.png |  |
| 04-ide-badge | ok | 303 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7483 /tmp/lcx-ui-probe/2026-11-27T13-09-50-717Z/artifacts/04-ide-badge.png | /tmp/lcx-ui-probe/2026-11-27T13-09-50-717Z/artifacts/04-ide-badge.web.png |  |
| 05-inbox-open | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7483 /tmp/lcx-ui-probe/2026-11-27T13-09-50-717Z/artifacts/05-inbox-open.png | /tmp/lcx-ui-probe/2026-11-27T13-09-50-717Z/artifacts/05-inbox-open.web.png |  |
| 06-approved | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7483 /tmp/lcx-ui-probe/2026-11-27T13-09-50-717Z/artifacts/06-inbox-approved.png | /tmp/lcx-ui-probe/2026-11-27T13-09-50-717Z/artifacts/06-inbox-approved.web.png |  |
| 07-agents-agree | ok | 402 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7483 /tmp/lcx-ui-probe/2026-11-27T13-09-50-717Z/artifacts/07-agents-after.png | /tmp/lcx-ui-probe/2026-11-27T13-09-50-717Z/artifacts/07-agents-after.web.png |  |
