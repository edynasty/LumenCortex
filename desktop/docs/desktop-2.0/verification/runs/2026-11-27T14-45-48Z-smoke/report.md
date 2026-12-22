# UI probe report: smoke

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"bb8fc2c88247a00245e08c89909d1329664adece-dirty","commitSource":"ldflags","builtAt":"2026-11-27T14:45:19Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T14-45-48-138Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-ready | ok | 103 | - | - |  |
| 02-open-project | ok | 101 | - | - |  |
| 03-project-open | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7672 /tmp/lcx-ui-probe/2026-11-27T14-45-48-138Z/artifacts/03-project-open.png | /tmp/lcx-ui-probe/2026-11-27T14-45-48-138Z/artifacts/03-project-open.web.png |  |
| 04-isolation | ok | 101 | - | - |  |
| 05-main-pane | ok | 205 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7672 /tmp/lcx-ui-probe/2026-11-27T14-45-48-138Z/artifacts/05-new-thread.png | /tmp/lcx-ui-probe/2026-11-27T14-45-48-138Z/artifacts/05-new-thread.web.png |  |
