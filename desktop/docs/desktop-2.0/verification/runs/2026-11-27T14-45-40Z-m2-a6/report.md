# UI probe report: m2-a6

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"bb8fc2c88247a00245e08c89909d1329664adece-dirty","commitSource":"ldflags","builtAt":"2026-11-27T14:45:19Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T14-45-40-300Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-gate-header | ok | 405 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7670 /tmp/lcx-ui-probe/2026-11-27T14-45-40-300Z/artifacts/02-gate-header.png | /tmp/lcx-ui-probe/2026-11-27T14-45-40-300Z/artifacts/02-gate-header.web.png |  |
| 03-english | ok | 102 | - | - |  |
| 04-inspector-320 | ok | 305 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7670 /tmp/lcx-ui-probe/2026-11-27T14-45-40-300Z/artifacts/04-inspector-320.png | /tmp/lcx-ui-probe/2026-11-27T14-45-40-300Z/artifacts/04-inspector-320.web.png |  |
| 05-inspector-280 | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7670 /tmp/lcx-ui-probe/2026-11-27T14-45-40-300Z/artifacts/05-inspector-280.png | /tmp/lcx-ui-probe/2026-11-27T14-45-40-300Z/artifacts/05-inspector-280.web.png |  |
