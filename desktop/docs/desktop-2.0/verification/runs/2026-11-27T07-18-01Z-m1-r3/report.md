# UI probe report: m1-r3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"b565bd68906beff663beb7038ac8a2cc89787791-dirty","commitSource":"ldflags","builtAt":"2026-11-27T07:16:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T07-18-01-101Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-threads | ok | 810 | - | - |  |
| 03-geometry-dark-1440 | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6378 /tmp/lcx-ui-probe/2026-11-27T07-18-01-101Z/artifacts/03-r3-zh-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T07-18-01-101Z/artifacts/03-r3-zh-dark-1440.web.png |  |
| 04-drag-zone | ok | 102 | - | - |  |
| 05-drag-inactive | ok | 101 | - | - |  |
| 06-drag-active | ok | 103 | - | - |  |
| 07-tab-press | ok | 102 | - | - |  |
| 08-tab-reorder | ok | 103 | - | - |  |
| 09-cmd-t | ok | 202 | - | - |  |
| 10-cmd-w | ok | 101 | - | - |  |
| 11-narrow-560 | ok | 405 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6378 /tmp/lcx-ui-probe/2026-11-27T07-18-01-101Z/artifacts/11-r3-zh-dark-560.png | /tmp/lcx-ui-probe/2026-11-27T07-18-01-101Z/artifacts/11-r3-zh-dark-560.web.png |  |
| 12-narrow-drag | ok | 102 | - | - |  |
| 13-narrow-moved | ok | 102 | - | - |  |
| 14-light-theme | ok | 102 | - | - |  |
| 15-light-1440 | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6378 /tmp/lcx-ui-probe/2026-11-27T07-18-01-101Z/artifacts/15-r3-zh-light-1440.png | /tmp/lcx-ui-probe/2026-11-27T07-18-01-101Z/artifacts/15-r3-zh-light-1440.web.png |  |
| 16-light-collapsed | ok | 306 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6378 /tmp/lcx-ui-probe/2026-11-27T07-18-01-101Z/artifacts/16-r3-zh-light-1440-collapsed.png | /tmp/lcx-ui-probe/2026-11-27T07-18-01-101Z/artifacts/16-r3-zh-light-1440-collapsed.web.png |  |
