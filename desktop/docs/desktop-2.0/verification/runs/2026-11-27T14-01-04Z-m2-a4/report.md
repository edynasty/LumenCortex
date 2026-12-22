# UI probe report: m2-a4

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"4482b498a6695a6286452ef8c4f0798ffe74ce61-dirty","commitSource":"ldflags","builtAt":"2026-11-27T13:55:32Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T14-01-04-660Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 104 | - | - |  |
| 02-sessions | ok | 203 | - | - |  |
| 03-pin-a | ok | 404 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7632 /tmp/lcx-ui-probe/2026-11-27T14-01-04-660Z/artifacts/03-pin-a.png | /tmp/lcx-ui-probe/2026-11-27T14-01-04-660Z/artifacts/03-pin-a.web.png |  |
| 04-b-in-front | ok | 306 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7632 /tmp/lcx-ui-probe/2026-11-27T14-01-04-660Z/artifacts/04-pinned-b-in-front.png | /tmp/lcx-ui-probe/2026-11-27T14-01-04-660Z/artifacts/04-pinned-b-in-front.web.png |  |
| 05-before-restart | ok | 806 | - | - |  |
| 06-after-restart | ok | 1313 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7639 /tmp/lcx-ui-probe/2026-11-27T14-01-04-660Z/artifacts/06-after-restart.png | /tmp/lcx-ui-probe/2026-11-27T14-01-04-660Z/artifacts/06-after-restart.web.png |  |
