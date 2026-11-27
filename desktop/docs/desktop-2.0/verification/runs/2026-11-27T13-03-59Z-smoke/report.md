# UI probe report: smoke

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"bb868e7096fc67d6419908fedbcc8c95e37246d3-dirty","commitSource":"ldflags","builtAt":"2026-11-27T13:03:08Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T13-03-59-800Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-ready | ok | 105 | - | - |  |
| 02-open-project | ok | 103 | - | - |  |
| 03-project-open | ok | 244 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7428 /tmp/lcx-ui-probe/2026-11-27T13-03-59-800Z/artifacts/03-project-open.png | /tmp/lcx-ui-probe/2026-11-27T13-03-59-800Z/artifacts/03-project-open.web.png |  |
| 04-isolation | ok | 202 | - | - |  |
| 05-main-pane | ok | 210 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7428 /tmp/lcx-ui-probe/2026-11-27T13-03-59-800Z/artifacts/05-new-thread.png | /tmp/lcx-ui-probe/2026-11-27T13-03-59-800Z/artifacts/05-new-thread.web.png |  |
