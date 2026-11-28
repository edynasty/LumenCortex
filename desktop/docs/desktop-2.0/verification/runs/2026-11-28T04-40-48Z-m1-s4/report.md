# UI probe report: m1-s4

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:35:51Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-threads | ok | 1629 | - | - |  |
| 03-palette | ok | 207 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9241 /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/03-palette-query.png | /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/03-palette-query.web.png |  |
| 04-palette-closed | ok | 102 | - | - |  |
| 05-go-to-file | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9241 /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/05-go-to-file.png | /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/05-go-to-file.web.png |  |
| 06-ide-editor | ok | 513 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9241 /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/06-ide-editor.png | /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/06-ide-editor.web.png |  |
| 07-f6 | ok | 101 | - | - |  |
| 08-reset-layout | ok | 305 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9241 /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/08-reset-layout.png | /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/08-reset-layout.web.png |  |
| 09-agents-820 | ok | 407 | - | - |  |
| 10-all-tabs | ok | 205 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9241 /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/10-all-tabs-820.png | /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/10-all-tabs-820.web.png |  |
| 11-all-tabs-picked | ok | 101 | - | - |  |
| 12-all-tabs-again | ok | 108 | - | - |  |
| 13-width-lock | ok | 221 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9241 /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/13-width-lock-820.png | /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/13-width-lock-820.web.png |  |
| 14-width-lock-real | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9241 /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/14-width-lock-real.png | /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/14-width-lock-real.web.png |  |
| 15-all-tabs-running | ok | 1318 | - | - |  |
| 16-all-tabs-arrows | ok | 1116 | - | - |  |
| 17-all-tabs-rerender | ok | 7423 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9241 /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/17-all-tabs-running.png | /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/17-all-tabs-running.web.png |  |
| 18-all-tabs-running-picked | ok | 101 | - | - |  |
| 19-palette-all-commands | ok | 204 | - | - |  |
| 20-palette-last-command | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9241 /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/20-palette-last-command.png | /tmp/lcx-ui-probe/2026-11-28T04-40-48-682Z/artifacts/20-palette-last-command.web.png |  |
| 21-all-tabs-f6 | ok | 203 | - | - |  |
| 22-all-tabs-f6-closed | ok | 102 | - | - |  |
