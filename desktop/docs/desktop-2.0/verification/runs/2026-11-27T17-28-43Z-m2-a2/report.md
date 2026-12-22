# UI probe report: m2-a2

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"d863c3f490b5859d6d736b920aa89dcd88a430b0-dirty","commitSource":"ldflags","builtAt":"2026-11-27T17:23:11Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T17-28-43-740Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-home-empty | ok | 105 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8203 /tmp/lcx-ui-probe/2026-11-27T17-28-43-740Z/artifacts/02-home-empty-1440.png | /tmp/lcx-ui-probe/2026-11-27T17-28-43-740Z/artifacts/02-home-empty-1440.web.png |  |
| 03-sessions | ok | 3438 | - | - |  |
| 04-home | ok | 1210 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8203 /tmp/lcx-ui-probe/2026-11-27T17-28-43-740Z/artifacts/04-home-1440.png | /tmp/lcx-ui-probe/2026-11-27T17-28-43-740Z/artifacts/04-home-1440.web.png |  |
| 05-run-ends | ok | 8420 | - | - |  |
| 06-open-row | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8203 /tmp/lcx-ui-probe/2026-11-27T17-28-43-740Z/artifacts/06-home-opened-thread.png | /tmp/lcx-ui-probe/2026-11-27T17-28-43-740Z/artifacts/06-home-opened-thread.web.png |  |
| 07-see-all | ok | 305 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8203 /tmp/lcx-ui-probe/2026-11-27T17-28-43-740Z/artifacts/07-home-see-all.png | /tmp/lcx-ui-probe/2026-11-27T17-28-43-740Z/artifacts/07-home-see-all.web.png |  |
| 08-narrow | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8203 /tmp/lcx-ui-probe/2026-11-27T17-28-43-740Z/artifacts/08-home-560.png | /tmp/lcx-ui-probe/2026-11-27T17-28-43-740Z/artifacts/08-home-560.web.png |  |
