# UI probe report: m1-s2

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"5665869b8c19a9f604b86796b4810d2795dd7a50-dirty","commitSource":"ldflags","builtAt":"2026-11-27T08:01:18Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-welcome-settings-sheet | ok | 503 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6682 /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/01-welcome-settings-sheet.png | /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/01-welcome-settings-sheet.web.png |  |
| 02-open-project | ok | 101 | - | - |  |
| 03-project-open | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6682 /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/03-project-open.png | /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/03-project-open.web.png |  |
| 04-settings-tab | ok | 204 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6682 /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/04-settings-tab.png | /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/04-settings-tab.web.png |  |
| 05-pane-history | ok | 303 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6682 /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/05-models-then-back.png | /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/05-models-then-back.web.png |  |
| 06-shortcuts-pane | ok | 303 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6682 /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/06-shortcuts-pane.png | /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/06-shortcuts-pane.web.png |  |
| 07-close-reopen | ok | 303 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6682 /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/07-reopened.png | /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/07-reopened.web.png |  |
| 08-narrow | ok | 404 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l6682 /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/08-narrow-560.png | /tmp/lcx-ui-probe/2026-11-27T08-03-50-822Z/artifacts/08-narrow-560.web.png |  |
