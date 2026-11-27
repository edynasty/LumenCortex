# UI probe report: m2-a4

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"9f43d04b19a1d99b7d2075eca3560f1591969cbd-dirty","commitSource":"ldflags","builtAt":"2026-11-27T15:41:00Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T15-51-23-061Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-sessions | ok | 204 | - | - |  |
| 03-pin-a | ok | 409 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7910 /tmp/lcx-ui-probe/2026-11-27T15-51-23-061Z/artifacts/03-pin-a.png | /tmp/lcx-ui-probe/2026-11-27T15-51-23-061Z/artifacts/03-pin-a.web.png |  |
| 04-b-in-front | ok | 303 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7910 /tmp/lcx-ui-probe/2026-11-27T15-51-23-061Z/artifacts/04-pinned-b-in-front.png | /tmp/lcx-ui-probe/2026-11-27T15-51-23-061Z/artifacts/04-pinned-b-in-front.web.png |  |
| 05-before-restart | ok | 807 | - | - |  |
| 06-after-restart | ok | 1211 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7916 /tmp/lcx-ui-probe/2026-11-27T15-51-23-061Z/artifacts/06-after-restart.png | /tmp/lcx-ui-probe/2026-11-27T15-51-23-061Z/artifacts/06-after-restart.web.png |  |
