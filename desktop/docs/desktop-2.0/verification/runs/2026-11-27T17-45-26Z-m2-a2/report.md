# UI probe report: m2-a2

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"c1873513fb41b2b51fcd1a807cb9ed8d44579731-dirty","commitSource":"ldflags","builtAt":"2026-11-27T17:44:07Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T17-45-26-450Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-home-empty | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8249 /tmp/lcx-ui-probe/2026-11-27T17-45-26-450Z/artifacts/02-home-empty-1440.png | /tmp/lcx-ui-probe/2026-11-27T17-45-26-450Z/artifacts/02-home-empty-1440.web.png |  |
| 03-sessions | ok | 3441 | - | - |  |
| 04-home | ok | 1112 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8249 /tmp/lcx-ui-probe/2026-11-27T17-45-26-450Z/artifacts/04-home-1440.png | /tmp/lcx-ui-probe/2026-11-27T17-45-26-450Z/artifacts/04-home-1440.web.png |  |
| 05-run-ends | ok | 8409 | - | - |  |
| 06-open-row | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8249 /tmp/lcx-ui-probe/2026-11-27T17-45-26-450Z/artifacts/06-home-opened-thread.png | /tmp/lcx-ui-probe/2026-11-27T17-45-26-450Z/artifacts/06-home-opened-thread.web.png |  |
| 07-see-all | ok | 303 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8249 /tmp/lcx-ui-probe/2026-11-27T17-45-26-450Z/artifacts/07-home-see-all.png | /tmp/lcx-ui-probe/2026-11-27T17-45-26-450Z/artifacts/07-home-see-all.web.png |  |
| 08-narrow | ok | 404 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8249 /tmp/lcx-ui-probe/2026-11-27T17-45-26-450Z/artifacts/08-home-560.png | /tmp/lcx-ui-probe/2026-11-27T17-45-26-450Z/artifacts/08-home-560.web.png |  |
