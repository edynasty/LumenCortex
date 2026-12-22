# UI probe report: m2-a1

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"b565bd68906beff663beb7038ac8a2cc89787791-dirty","commitSource":"ldflags","builtAt":"2026-11-27T07:16:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-sessions | ok | 3435 | - | - |  |
| 03-list | ok | 1110 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6427 /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/03-sessions-list-1440.png | /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/03-sessions-list-1440.web.png |  |
| 04-board | ok | 1211 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6427 /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/04-sessions-board-1440.png | /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/04-sessions-board-1440.web.png |  |
| 05-run-ends | ok | 7264 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6427 /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/05-sessions-board-run-ended.png | /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/05-sessions-board-run-ended.web.png |  |
| 06-open-card | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6427 /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/06-sessions-opened-thread.png | /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/06-sessions-opened-thread.web.png |  |
| 07-back-to-board | ok | 203 | - | - |  |
| 08-find-narrow | ok | 506 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6427 /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/08-sessions-list-700.png | /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/08-sessions-list-700.web.png |  |
| 09-row-menu | ok | 105 | - | - |  |
| 10-menu-open | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6427 /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/10-sessions-row-menu-700.png | /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/10-sessions-row-menu-700.web.png |  |
| 11-archived | ok | 403 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6427 /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/11-sessions-archived-1440.png | /tmp/lcx-ui-probe/2026-11-27T07-20-38-629Z/artifacts/11-sessions-archived-1440.web.png |  |
| 12-key-menu | ok | 203 | - | - |  |
| 13-escape | ok | 101 | - | - |  |
