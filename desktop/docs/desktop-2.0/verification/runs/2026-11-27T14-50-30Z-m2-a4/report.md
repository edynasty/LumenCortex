# UI probe report: m2-a4

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"bb8fc2c88247a00245e08c89909d1329664adece-dirty","commitSource":"ldflags","builtAt":"2026-11-27T14:45:19Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T14-50-30-820Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-sessions | ok | 202 | - | - |  |
| 03-pin-a | ok | 405 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7745 /tmp/lcx-ui-probe/2026-11-27T14-50-30-820Z/artifacts/03-pin-a.png | /tmp/lcx-ui-probe/2026-11-27T14-50-30-820Z/artifacts/03-pin-a.web.png |  |
| 04-b-in-front | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7745 /tmp/lcx-ui-probe/2026-11-27T14-50-30-820Z/artifacts/04-pinned-b-in-front.png | /tmp/lcx-ui-probe/2026-11-27T14-50-30-820Z/artifacts/04-pinned-b-in-front.web.png |  |
| 05-before-restart | ok | 808 | - | - |  |
| 06-after-restart | ok | 1314 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7752 /tmp/lcx-ui-probe/2026-11-27T14-50-30-820Z/artifacts/06-after-restart.png | /tmp/lcx-ui-probe/2026-11-27T14-50-30-820Z/artifacts/06-after-restart.web.png |  |
