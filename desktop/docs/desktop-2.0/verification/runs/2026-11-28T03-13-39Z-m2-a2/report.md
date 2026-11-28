# UI probe report: m2-a2

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-13-39Z-m2-a2`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 104 | - | - |  |
| 02-home-empty | ok | 207 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9018 /tmp/lcx-a7-reg/2026-11-28T03-13-39Z-m2-a2/artifacts/02-home-empty-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-13-39Z-m2-a2/artifacts/02-home-empty-1440.web.png |  |
| 03-sessions | ok | 3561 | - | - |  |
| 04-home | ok | 1117 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9018 /tmp/lcx-a7-reg/2026-11-28T03-13-39Z-m2-a2/artifacts/04-home-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-13-39Z-m2-a2/artifacts/04-home-1440.web.png |  |
| 05-run-ends | ok | 8732 | - | - |  |
| 06-open-row | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9018 /tmp/lcx-a7-reg/2026-11-28T03-13-39Z-m2-a2/artifacts/06-home-opened-thread.png | /tmp/lcx-a7-reg/2026-11-28T03-13-39Z-m2-a2/artifacts/06-home-opened-thread.web.png |  |
| 07-see-all | ok | 306 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9018 /tmp/lcx-a7-reg/2026-11-28T03-13-39Z-m2-a2/artifacts/07-home-see-all.png | /tmp/lcx-a7-reg/2026-11-28T03-13-39Z-m2-a2/artifacts/07-home-see-all.web.png |  |
| 08-narrow | ok | 428 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9018 /tmp/lcx-a7-reg/2026-11-28T03-13-39Z-m2-a2/artifacts/08-home-560.png | /tmp/lcx-a7-reg/2026-11-28T03-13-39Z-m2-a2/artifacts/08-home-560.web.png |  |
