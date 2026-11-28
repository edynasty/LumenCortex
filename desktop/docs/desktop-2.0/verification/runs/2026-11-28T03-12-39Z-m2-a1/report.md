# UI probe report: m2-a1

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-sessions | ok | 3669 | - | - |  |
| 03-list | ok | 1114 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9000 /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/03-sessions-list-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/03-sessions-list-1440.web.png |  |
| 04-board | ok | 1212 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9000 /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/04-sessions-board-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/04-sessions-board-1440.web.png |  |
| 05-run-ends | ok | 7123 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9000 /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/05-sessions-board-run-ended.png | /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/05-sessions-board-run-ended.web.png |  |
| 06-open-card | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9000 /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/06-sessions-opened-thread.png | /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/06-sessions-opened-thread.web.png |  |
| 07-back-to-board | ok | 203 | - | - |  |
| 08-find-narrow | ok | 507 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9000 /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/08-sessions-list-700.png | /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/08-sessions-list-700.web.png |  |
| 09-row-menu | ok | 102 | - | - |  |
| 10-menu-open | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9000 /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/10-sessions-row-menu-700.png | /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/10-sessions-row-menu-700.web.png |  |
| 11-archived | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9000 /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/11-sessions-archived-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-12-39Z-m2-a1/artifacts/11-sessions-archived-1440.web.png |  |
| 12-key-menu | ok | 204 | - | - |  |
| 13-escape | ok | 102 | - | - |  |
