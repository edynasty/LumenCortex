# UI probe report: m2-a7

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-04-38Z-m2-a7`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-tool-run | ok | 513 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8917 /tmp/lcx-a7-reg/2026-11-28T03-04-38Z-m2-a7/artifacts/02-timeline-run.png | /tmp/lcx-a7-reg/2026-11-28T03-04-38Z-m2-a7/artifacts/02-timeline-run.web.png |  |
| 03-tool-detail | ok | 103 | - | - |  |
| 04-tool-detail | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8917 /tmp/lcx-a7-reg/2026-11-28T03-04-38Z-m2-a7/artifacts/04-timeline-detail.png | /tmp/lcx-a7-reg/2026-11-28T03-04-38Z-m2-a7/artifacts/04-timeline-detail.web.png |  |
| 05-pause | ok | 14027 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8917 /tmp/lcx-a7-reg/2026-11-28T03-04-38Z-m2-a7/artifacts/05-timeline-paused.png | /tmp/lcx-a7-reg/2026-11-28T03-04-38Z-m2-a7/artifacts/05-timeline-paused.web.png |  |
| 06-resume | ok | 508 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8917 /tmp/lcx-a7-reg/2026-11-28T03-04-38Z-m2-a7/artifacts/06-timeline-resumed.png | /tmp/lcx-a7-reg/2026-11-28T03-04-38Z-m2-a7/artifacts/06-timeline-resumed.web.png |  |
