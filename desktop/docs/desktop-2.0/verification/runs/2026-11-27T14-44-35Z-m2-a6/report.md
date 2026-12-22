# UI probe report: m2-a6

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"fe050b265e3f577c6abca5694d2c1a29d41c76c7-dirty","commitSource":"ldflags","builtAt":"2026-11-27T14:44:14Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T14-44-35-718Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-gate-header | ok | 407 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7668 /tmp/lcx-ui-probe/2026-11-27T14-44-35-718Z/artifacts/02-gate-header.png | /tmp/lcx-ui-probe/2026-11-27T14-44-35-718Z/artifacts/02-gate-header.web.png |  |
| 03-english | ok | 103 | - | - |  |
| 04-inspector-320 | ok | 306 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7668 /tmp/lcx-ui-probe/2026-11-27T14-44-35-718Z/artifacts/04-inspector-320.png | /tmp/lcx-ui-probe/2026-11-27T14-44-35-718Z/artifacts/04-inspector-320.web.png |  |
| 05-inspector-280 | ok | 408 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7668 /tmp/lcx-ui-probe/2026-11-27T14-44-35-718Z/artifacts/05-inspector-280.png | /tmp/lcx-ui-probe/2026-11-27T14-44-35-718Z/artifacts/05-inspector-280.web.png |  |
