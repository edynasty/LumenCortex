# UI probe report: m2-a8

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"32c2fc65359f01958d2995dd77ac5bdb84236e55-dirty","commitSource":"ldflags","builtAt":"2026-11-28T11:07:21Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T11-08-36-664Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-session | ok | 621 | - | - |  |
| 03-run-cell | ok | 718 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10343 /tmp/lcx-ui-probe/2026-11-28T11-08-36-664Z/artifacts/03-notebook-run.png | /tmp/lcx-ui-probe/2026-11-28T11-08-36-664Z/artifacts/03-notebook-run.web.png |  |
| 04-type-unsaved | ok | 103 | - | - |  |
| 05-left | ok | 103 | - | - |  |
| 06-restored | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10343 /tmp/lcx-ui-probe/2026-11-28T11-08-36-664Z/artifacts/06-notebook-restored.png | /tmp/lcx-ui-probe/2026-11-28T11-08-36-664Z/artifacts/06-notebook-restored.web.png |  |
| 07-mouse-leave | ok | 101 | - | - |  |
| 08-saved | ok | 203 | - | - |  |
