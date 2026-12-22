# UI probe report: m3-tether

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"aadf02366ca9c4de970200cca8f52bf2dbd4b17d-dirty","commitSource":"ldflags","builtAt":"2026-11-27T22:58:47Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T22-59-09-949Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-sessions | ok | 102 | - | - |  |
| 03-open-a | ok | 202 | - | - |  |
| 04-follow | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8291 /tmp/lcx-ui-probe/2026-11-27T22-59-09-949Z/artifacts/04-tether-follow-1440.png | /tmp/lcx-ui-probe/2026-11-27T22-59-09-949Z/artifacts/04-tether-follow-1440.web.png |  |
| 05-terminal | ok | 102 | - | - |  |
| 06-marker | ok | 203 | - | - |  |
| 07-menu | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8291 /tmp/lcx-ui-probe/2026-11-27T22-59-09-949Z/artifacts/07-tether-menu-1440.png | /tmp/lcx-ui-probe/2026-11-27T22-59-09-949Z/artifacts/07-tether-menu-1440.web.png |  |
| 08-pinned | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8291 /tmp/lcx-ui-probe/2026-11-27T22-59-09-949Z/artifacts/08-tether-pinned-project-1440.png | /tmp/lcx-ui-probe/2026-11-27T22-59-09-949Z/artifacts/08-tether-pinned-project-1440.web.png |  |
| 09-pin-a | ok | 1211 | - | - |  |
| 10-after-restart | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8300 /tmp/lcx-ui-probe/2026-11-27T22-59-09-949Z/artifacts/10-tether-after-restart-1440.png | /tmp/lcx-ui-probe/2026-11-27T22-59-09-949Z/artifacts/10-tether-after-restart-1440.web.png |  |
