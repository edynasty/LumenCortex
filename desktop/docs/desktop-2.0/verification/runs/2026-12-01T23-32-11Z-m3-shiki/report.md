# UI probe report: m3-shiki

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-dt-implementation/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"063c44543d57621840501f157bc584268980796e-dirty","commitSource":"ldflags","builtAt":"2026-12-01T23:28:45Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-12-01T23-32-11-047Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-regexp-features | ok | 103 | - | - |  |
| 03-highlight-dark | ok | 2842 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l21942 /tmp/lcx-ui-probe/2026-12-01T23-32-11-047Z/artifacts/03-shiki-dark.png | /tmp/lcx-ui-probe/2026-12-01T23-32-11-047Z/artifacts/03-shiki-dark.web.png |  |
| 04-light-theme | ok | 102 | - | - |  |
| 05-highlight-light | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l21942 /tmp/lcx-ui-probe/2026-12-01T23-32-11-047Z/artifacts/05-shiki-light.png | /tmp/lcx-ui-probe/2026-12-01T23-32-11-047Z/artifacts/05-shiki-light.web.png |  |
