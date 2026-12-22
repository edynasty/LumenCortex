# UI probe report: smoke

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-harness/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6ed5565b38ca210b4120ab59b2f932632c95c49a-dirty","commitSource":"ldflags","builtAt":"2026-11-27T23:27:56Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-b21049c-desktop-harness","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T23-28-50-180Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-ready | ok | 103 | - | - |  |
| 02-open-project | ok | 104 | - | - |  |
| 03-project-open | ok | 104 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8387 /tmp/lcx-ui-probe/2026-11-27T23-28-50-180Z/artifacts/03-project-open.png | /tmp/lcx-ui-probe/2026-11-27T23-28-50-180Z/artifacts/03-project-open.web.png |  |
| 04-isolation | ok | 103 | - | - |  |
| 05-main-pane | ok | 105 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8387 /tmp/lcx-ui-probe/2026-11-27T23-28-50-180Z/artifacts/05-new-thread.png | /tmp/lcx-ui-probe/2026-11-27T23-28-50-180Z/artifacts/05-new-thread.web.png |  |
