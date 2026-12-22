# UI probe report: smoke

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-05-06Z-smoke`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-ready | ok | 204 | - | - |  |
| 02-open-project | ok | 101 | - | - |  |
| 03-project-open | ok | 104 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8924 /tmp/lcx-a7-reg/2026-11-28T03-05-06Z-smoke/artifacts/03-project-open.png | /tmp/lcx-a7-reg/2026-11-28T03-05-06Z-smoke/artifacts/03-project-open.web.png |  |
| 04-isolation | ok | 102 | - | - |  |
| 05-main-pane | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8924 /tmp/lcx-a7-reg/2026-11-28T03-05-06Z-smoke/artifacts/05-new-thread.png | /tmp/lcx-a7-reg/2026-11-28T03-05-06Z-smoke/artifacts/05-new-thread.web.png |  |
