# UI probe report: m1-s4

- result: **fail**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"e5fe07880455824d5df28f3e914c90735e6bcf8b","commitSource":"ldflags","builtAt":"2026-11-27T07:02:31Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T07-10-07-259Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-threads | ok | 910 | - | - |  |
| 03-palette | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6300 /tmp/lcx-ui-probe/2026-11-27T07-10-07-259Z/artifacts/03-palette-query.png | /tmp/lcx-ui-probe/2026-11-27T07-10-07-259Z/artifacts/03-palette-query.web.png |  |
| 04-palette-closed | ok | 204 | - | - |  |
| 05-go-to-file | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6300 /tmp/lcx-ui-probe/2026-11-27T07-10-07-259Z/artifacts/05-go-to-file.png | /tmp/lcx-ui-probe/2026-11-27T07-10-07-259Z/artifacts/05-go-to-file.web.png |  |
| 06-ide-editor | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6300 /tmp/lcx-ui-probe/2026-11-27T07-10-07-259Z/artifacts/06-ide-editor.png | /tmp/lcx-ui-probe/2026-11-27T07-10-07-259Z/artifacts/06-ide-editor.web.png |  |
| 07-f6 | ok | 102 | - | - |  |
| 08-reset-layout | FAIL | 405 | - | - | step returned pass: false |
