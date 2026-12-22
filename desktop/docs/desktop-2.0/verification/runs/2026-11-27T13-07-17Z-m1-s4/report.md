# UI probe report: m1-s4

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"bb868e7096fc67d6419908fedbcc8c95e37246d3-dirty","commitSource":"ldflags","builtAt":"2026-11-27T13:03:08Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-threads | ok | 807 | - | - |  |
| 03-palette | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7455 /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/03-palette-query.png | /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/03-palette-query.web.png |  |
| 04-palette-closed | ok | 101 | - | - |  |
| 05-go-to-file | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7455 /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/05-go-to-file.png | /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/05-go-to-file.web.png |  |
| 06-ide-editor | ok | 205 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7455 /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/06-ide-editor.png | /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/06-ide-editor.web.png |  |
| 07-f6 | ok | 101 | - | - |  |
| 08-reset-layout | ok | 303 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7455 /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/08-reset-layout.png | /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/08-reset-layout.web.png |  |
| 09-agents-820 | ok | 304 | - | - |  |
| 10-all-tabs | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7455 /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/10-all-tabs-820.png | /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/10-all-tabs-820.web.png |  |
| 11-all-tabs-picked | ok | 101 | - | - |  |
| 12-all-tabs-again | ok | 101 | - | - |  |
| 13-width-lock | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7455 /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/13-width-lock-820.png | /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/13-width-lock-820.web.png |  |
| 14-width-lock-real | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7455 /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/14-width-lock-real.png | /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/14-width-lock-real.web.png |  |
| 15-all-tabs-running | ok | 1314 | - | - |  |
| 16-all-tabs-arrows | ok | 1210 | - | - |  |
| 17-all-tabs-rerender | ok | 7061 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7455 /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/17-all-tabs-running.png | /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/17-all-tabs-running.web.png |  |
| 18-all-tabs-running-picked | ok | 102 | - | - |  |
| 19-palette-all-commands | ok | 202 | - | - |  |
| 20-palette-last-command | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7455 /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/20-palette-last-command.png | /tmp/lcx-ui-probe/2026-11-27T13-07-17-847Z/artifacts/20-palette-last-command.web.png |  |
| 21-all-tabs-f6 | ok | 102 | - | - |  |
| 22-all-tabs-f6-closed | ok | 101 | - | - |  |
