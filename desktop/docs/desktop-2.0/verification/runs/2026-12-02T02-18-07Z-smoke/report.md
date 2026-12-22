# UI probe report: smoke

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-dt-implementation/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"a357cd6cb96f9e6220da707846ca60bb4cb5e073-dirty","commitSource":"ldflags","builtAt":"2026-12-02T02:17:02Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-12-02T02-18-07-151Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-ready | ok | 102 | - | - |  |
| 02-open-project | ok | 101 | - | - |  |
| 03-project-open | ok | 102 | /tmp/lcx-ui-probe/2026-12-02T02-18-07-151Z/artifacts/03-project-open.png | /tmp/lcx-ui-probe/2026-12-02T02-18-07-151Z/artifacts/03-project-open.web.png |  |
| 04-isolation | ok | 101 | - | - |  |
| 05-main-pane | ok | 101 | /tmp/lcx-ui-probe/2026-12-02T02-18-07-151Z/artifacts/05-new-thread.png | /tmp/lcx-ui-probe/2026-12-02T02-18-07-151Z/artifacts/05-new-thread.web.png |  |
