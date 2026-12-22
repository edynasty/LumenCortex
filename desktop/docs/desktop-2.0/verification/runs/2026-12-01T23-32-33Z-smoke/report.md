# UI probe report: smoke

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-dt-implementation/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"063c44543d57621840501f157bc584268980796e-dirty","commitSource":"ldflags","builtAt":"2026-12-01T23:28:45Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-12-01T23-32-33-098Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-ready | ok | 101 | - | - |  |
| 02-open-project | ok | 102 | - | - |  |
| 03-project-open | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l21948 /tmp/lcx-ui-probe/2026-12-01T23-32-33-098Z/artifacts/03-project-open.png | /tmp/lcx-ui-probe/2026-12-01T23-32-33-098Z/artifacts/03-project-open.web.png |  |
| 04-isolation | ok | 102 | - | - |  |
| 05-main-pane | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l21948 /tmp/lcx-ui-probe/2026-12-01T23-32-33-098Z/artifacts/05-new-thread.png | /tmp/lcx-ui-probe/2026-12-01T23-32-33-098Z/artifacts/05-new-thread.web.png |  |
