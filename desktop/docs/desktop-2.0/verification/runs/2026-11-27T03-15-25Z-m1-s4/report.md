# UI probe report: m1-s4

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"18d1072ab27b27a172941e08a73b71e09f69564e","commitSource":"ldflags","builtAt":"2026-11-27T03:12:38Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-threads | ok | 808 | - | - |  |
| 03-palette | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5333 /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/03-palette-query.png | /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/03-palette-query.web.png |  |
| 04-palette-closed | ok | 102 | - | - |  |
| 05-go-to-file | ok | 201 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5333 /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/05-go-to-file.png | /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/05-go-to-file.web.png |  |
| 06-ide-editor | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5333 /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/06-ide-editor.png | /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/06-ide-editor.web.png |  |
| 07-f6 | ok | 102 | - | - |  |
| 08-reset-layout | ok | 306 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5333 /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/08-reset-layout.png | /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/08-reset-layout.web.png |  |
| 09-agents-820 | ok | 404 | - | - |  |
| 10-all-tabs | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5333 /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/10-all-tabs-820.png | /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/10-all-tabs-820.web.png |  |
| 11-all-tabs-picked | ok | 201 | - | - |  |
| 12-all-tabs-again | ok | 101 | - | - |  |
| 13-width-lock | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5333 /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/13-width-lock-820.png | /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/13-width-lock-820.web.png |  |
| 14-width-lock-real | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5333 /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/14-width-lock-real.png | /tmp/lcx-ui-probe/2026-11-27T03-15-25-150Z/artifacts/14-width-lock-real.web.png |  |
