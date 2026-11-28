# UI probe report: m1-r3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-05-52Z-m1-r3`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-threads | ok | 1520 | - | - |  |
| 03-geometry-dark-1440 | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8930 /tmp/lcx-a7-reg/2026-11-28T03-05-52Z-m1-r3/artifacts/03-r3-zh-dark-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-05-52Z-m1-r3/artifacts/03-r3-zh-dark-1440.web.png |  |
| 04-drag-zone | ok | 106 | - | - |  |
| 05-drag-inactive | ok | 102 | - | - |  |
| 06-drag-active | ok | 102 | - | - |  |
| 07-tab-press | ok | 103 | - | - |  |
| 08-tab-reorder | ok | 100 | - | - |  |
| 09-cmd-t | ok | 203 | - | - |  |
| 10-cmd-w | ok | 101 | - | - |  |
| 11-narrow-560 | ok | 307 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8930 /tmp/lcx-a7-reg/2026-11-28T03-05-52Z-m1-r3/artifacts/11-r3-zh-dark-560.png | /tmp/lcx-a7-reg/2026-11-28T03-05-52Z-m1-r3/artifacts/11-r3-zh-dark-560.web.png |  |
| 12-narrow-drag | ok | 102 | - | - |  |
| 13-narrow-moved | ok | 102 | - | - |  |
| 14-light-theme | ok | 103 | - | - |  |
| 15-light-1440 | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8930 /tmp/lcx-a7-reg/2026-11-28T03-05-52Z-m1-r3/artifacts/15-r3-zh-light-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-05-52Z-m1-r3/artifacts/15-r3-zh-light-1440.web.png |  |
| 16-light-collapsed | ok | 307 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8930 /tmp/lcx-a7-reg/2026-11-28T03-05-52Z-m1-r3/artifacts/16-r3-zh-light-1440-collapsed.png | /tmp/lcx-a7-reg/2026-11-28T03-05-52Z-m1-r3/artifacts/16-r3-zh-light-1440-collapsed.web.png |  |
