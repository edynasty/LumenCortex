# UI probe report: m2-a4

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"1ffa5157398207f951dc8438d58a8d78a15536f5-dirty","commitSource":"ldflags","builtAt":"2026-11-27T14:01:39Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T14-01-56-050Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-sessions | ok | 205 | - | - |  |
| 03-pin-a | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7641 /tmp/lcx-ui-probe/2026-11-27T14-01-56-050Z/artifacts/03-pin-a.png | /tmp/lcx-ui-probe/2026-11-27T14-01-56-050Z/artifacts/03-pin-a.web.png |  |
| 04-b-in-front | ok | 204 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7641 /tmp/lcx-ui-probe/2026-11-27T14-01-56-050Z/artifacts/04-pinned-b-in-front.png | /tmp/lcx-ui-probe/2026-11-27T14-01-56-050Z/artifacts/04-pinned-b-in-front.web.png |  |
| 05-before-restart | ok | 808 | - | - |  |
| 06-after-restart | ok | 1312 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7648 /tmp/lcx-ui-probe/2026-11-27T14-01-56-050Z/artifacts/06-after-restart.png | /tmp/lcx-ui-probe/2026-11-27T14-01-56-050Z/artifacts/06-after-restart.web.png |  |
