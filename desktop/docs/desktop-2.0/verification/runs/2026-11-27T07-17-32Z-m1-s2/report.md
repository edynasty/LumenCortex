# UI probe report: m1-s2

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"b565bd68906beff663beb7038ac8a2cc89787791-dirty","commitSource":"ldflags","builtAt":"2026-11-27T07:16:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-welcome-settings-sheet | ok | 507 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6372 /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/01-welcome-settings-sheet.png | /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/01-welcome-settings-sheet.web.png |  |
| 02-open-project | ok | 101 | - | - |  |
| 03-project-open | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6372 /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/03-project-open.png | /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/03-project-open.web.png |  |
| 04-settings-tab | ok | 305 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6372 /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/04-settings-tab.png | /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/04-settings-tab.web.png |  |
| 05-pane-history | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6372 /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/05-models-then-back.png | /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/05-models-then-back.web.png |  |
| 06-shortcuts-pane | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6372 /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/06-shortcuts-pane.png | /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/06-shortcuts-pane.web.png |  |
| 07-close-reopen | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6372 /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/07-reopened.png | /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/07-reopened.web.png |  |
| 08-narrow | ok | 405 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6372 /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/08-narrow-560.png | /tmp/lcx-ui-probe/2026-11-27T07-17-32-996Z/artifacts/08-narrow-560.web.png |  |
