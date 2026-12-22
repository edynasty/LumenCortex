# UI probe report: m2-a3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-14-02Z-m2-a3`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-gated-session | ok | 205 | - | - |  |
| 03-board-gate | ok | 405 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9027 /tmp/lcx-a7-reg/2026-11-28T03-14-02Z-m2-a3/artifacts/03-board-gate.png | /tmp/lcx-a7-reg/2026-11-28T03-14-02Z-m2-a3/artifacts/03-board-gate.web.png |  |
| 04-ide-badge | ok | 307 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9027 /tmp/lcx-a7-reg/2026-11-28T03-14-02Z-m2-a3/artifacts/04-ide-badge.png | /tmp/lcx-a7-reg/2026-11-28T03-14-02Z-m2-a3/artifacts/04-ide-badge.web.png |  |
| 05-inbox-open | ok | 104 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9027 /tmp/lcx-a7-reg/2026-11-28T03-14-02Z-m2-a3/artifacts/05-inbox-open.png | /tmp/lcx-a7-reg/2026-11-28T03-14-02Z-m2-a3/artifacts/05-inbox-open.web.png |  |
| 06-approved | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9027 /tmp/lcx-a7-reg/2026-11-28T03-14-02Z-m2-a3/artifacts/06-inbox-approved.png | /tmp/lcx-a7-reg/2026-11-28T03-14-02Z-m2-a3/artifacts/06-inbox-approved.web.png |  |
| 07-agents-agree | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9027 /tmp/lcx-a7-reg/2026-11-28T03-14-02Z-m2-a3/artifacts/07-agents-after.png | /tmp/lcx-a7-reg/2026-11-28T03-14-02Z-m2-a3/artifacts/07-agents-after.web.png |  |
