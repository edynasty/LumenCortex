# UI probe report: m2-a4

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"d863c3f490b5859d6d736b920aa89dcd88a430b0-dirty","commitSource":"ldflags","builtAt":"2026-11-27T17:23:11Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T17-29-23-731Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-sessions | ok | 102 | - | - |  |
| 03-pin-a | ok | 405 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8217 /tmp/lcx-ui-probe/2026-11-27T17-29-23-731Z/artifacts/03-pin-a.png | /tmp/lcx-ui-probe/2026-11-27T17-29-23-731Z/artifacts/03-pin-a.web.png |  |
| 04-b-in-front | ok | 305 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8217 /tmp/lcx-ui-probe/2026-11-27T17-29-23-731Z/artifacts/04-pinned-b-in-front.png | /tmp/lcx-ui-probe/2026-11-27T17-29-23-731Z/artifacts/04-pinned-b-in-front.web.png |  |
| 05-before-restart | ok | 809 | - | - |  |
| 06-after-restart | ok | 1277 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8223 /tmp/lcx-ui-probe/2026-11-27T17-29-23-731Z/artifacts/06-after-restart.png | /tmp/lcx-ui-probe/2026-11-27T17-29-23-731Z/artifacts/06-after-restart.web.png |  |
