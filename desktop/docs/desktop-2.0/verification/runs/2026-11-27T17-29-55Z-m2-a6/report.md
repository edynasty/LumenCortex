# UI probe report: m2-a6

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"d863c3f490b5859d6d736b920aa89dcd88a430b0-dirty","commitSource":"ldflags","builtAt":"2026-11-27T17:23:11Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T17-29-55-266Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-gate-header | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8231 /tmp/lcx-ui-probe/2026-11-27T17-29-55-266Z/artifacts/02-gate-header.png | /tmp/lcx-ui-probe/2026-11-27T17-29-55-266Z/artifacts/02-gate-header.web.png |  |
| 03-english | ok | 102 | - | - |  |
| 04-inspector-320 | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8231 /tmp/lcx-ui-probe/2026-11-27T17-29-55-266Z/artifacts/04-inspector-320.png | /tmp/lcx-ui-probe/2026-11-27T17-29-55-266Z/artifacts/04-inspector-320.web.png |  |
| 05-inspector-280 | ok | 300 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8231 /tmp/lcx-ui-probe/2026-11-27T17-29-55-266Z/artifacts/05-inspector-280.png | /tmp/lcx-ui-probe/2026-11-27T17-29-55-266Z/artifacts/05-inspector-280.web.png |  |
