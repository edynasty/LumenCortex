# UI probe report: m2-a7

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"5389396f39525c3d74bce73307d9faa8dbc51ad1-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:23:52Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-24-38Z-m2-a7`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-tool-run | ok | 505 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9136 /tmp/lcx-a7-reg/2026-11-28T03-24-38Z-m2-a7/artifacts/02-timeline-run.png | /tmp/lcx-a7-reg/2026-11-28T03-24-38Z-m2-a7/artifacts/02-timeline-run.web.png |  |
| 03-tool-detail | ok | 102 | - | - |  |
| 04-tool-detail | ok | 204 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9136 /tmp/lcx-a7-reg/2026-11-28T03-24-38Z-m2-a7/artifacts/04-timeline-detail.png | /tmp/lcx-a7-reg/2026-11-28T03-24-38Z-m2-a7/artifacts/04-timeline-detail.web.png |  |
| 05-pause | ok | 14022 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9136 /tmp/lcx-a7-reg/2026-11-28T03-24-38Z-m2-a7/artifacts/05-timeline-paused.png | /tmp/lcx-a7-reg/2026-11-28T03-24-38Z-m2-a7/artifacts/05-timeline-paused.web.png |  |
| 06-resume | ok | 408 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9136 /tmp/lcx-a7-reg/2026-11-28T03-24-38Z-m2-a7/artifacts/06-timeline-resumed.png | /tmp/lcx-a7-reg/2026-11-28T03-24-38Z-m2-a7/artifacts/06-timeline-resumed.web.png |  |
