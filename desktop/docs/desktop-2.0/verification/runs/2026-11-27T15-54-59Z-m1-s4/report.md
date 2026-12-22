# UI probe report: m1-s4

- result: **fail**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"9f43d04b19a1d99b7d2075eca3560f1591969cbd-dirty","commitSource":"ldflags","builtAt":"2026-11-27T15:41:00Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-threads | ok | 818 | - | - |  |
| 03-palette | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7949 /tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z/artifacts/03-palette-query.png | /tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z/artifacts/03-palette-query.web.png |  |
| 04-palette-closed | ok | 101 | - | - |  |
| 05-go-to-file | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7949 /tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z/artifacts/05-go-to-file.png | /tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z/artifacts/05-go-to-file.web.png |  |
| 06-ide-editor | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7949 /tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z/artifacts/06-ide-editor.png | /tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z/artifacts/06-ide-editor.web.png |  |
| 07-f6 | ok | 101 | - | - |  |
| 08-reset-layout | ok | 303 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7949 /tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z/artifacts/08-reset-layout.png | /tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z/artifacts/08-reset-layout.web.png |  |
| 09-agents-820 | ok | 401 | - | - |  |
| 10-all-tabs | ok | 105 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7949 /tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z/artifacts/10-all-tabs-820.png | /tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z/artifacts/10-all-tabs-820.web.png |  |
| 11-all-tabs-picked | ok | 203 | - | - |  |
| 12-all-tabs-again | ok | 101 | - | - |  |
| 13-width-lock | FAIL | 1347 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7949 /tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z/artifacts/13-width-lock-820.png | /tmp/lcx-ui-probe/2026-11-27T15-54-59-370Z/artifacts/13-width-lock-820.web.png | native click failed: the point is not on the app's window (covered by 搜狗输入法) |
