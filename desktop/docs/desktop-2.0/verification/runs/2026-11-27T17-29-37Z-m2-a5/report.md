# UI probe report: m2-a5

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"d863c3f490b5859d6d736b920aa89dcd88a430b0-dirty","commitSource":"ldflags","builtAt":"2026-11-27T17:23:11Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T17-29-37-946Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 104 | - | - |  |
| 02-sessions | ok | 509 | - | - |  |
| 03-blocked | ok | 616 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8225 /tmp/lcx-ui-probe/2026-11-27T17-29-37-946Z/artifacts/03-delivery-blocked.png | /tmp/lcx-ui-probe/2026-11-27T17-29-37-946Z/artifacts/03-delivery-blocked.web.png |  |
| 04-clean-checkout | ok | 305 | - | - |  |
| 05-ready | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8225 /tmp/lcx-ui-probe/2026-11-27T17-29-37-946Z/artifacts/05-delivery-ready.png | /tmp/lcx-ui-probe/2026-11-27T17-29-37-946Z/artifacts/05-delivery-ready.web.png |  |
| 06-confirm | ok | 407 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8225 /tmp/lcx-ui-probe/2026-11-27T17-29-37-946Z/artifacts/06-delivery-confirm.png | /tmp/lcx-ui-probe/2026-11-27T17-29-37-946Z/artifacts/06-delivery-confirm.web.png |  |
| 07-applied | ok | 610 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8225 /tmp/lcx-ui-probe/2026-11-27T17-29-37-946Z/artifacts/07-delivery-applied.png | /tmp/lcx-ui-probe/2026-11-27T17-29-37-946Z/artifacts/07-delivery-applied.web.png |  |
