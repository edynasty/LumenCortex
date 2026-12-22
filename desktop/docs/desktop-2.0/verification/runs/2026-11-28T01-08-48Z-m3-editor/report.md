# UI probe report: m3-editor

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"8a259ffc354c0b4ff2c878efc84c65cd893440c4-dirty","commitSource":"ldflags","builtAt":"2026-11-28T01:08:01Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 108 | - | - |  |
| 02-before | ok | 105 | - | - |  |
| 03-open-file | ok | 813 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8540 /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/03-editor-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/03-editor-dark-1440.web.png |  |
| 04-change-on-disk | ok | 204 | - | - |  |
| 05-fresh | ok | 203 | - | - |  |
| 06-read-only | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8540 /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/06-read-only-hint.png | /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/06-read-only-hint.web.png |  |
| 07-find | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8540 /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/07-find.png | /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/07-find.web.png |  |
| 08-ask | ok | 101 | - | - |  |
| 09-close | ok | 103 | - | - |  |
| 10-problems | ok | 507 | - | - |  |
| 11-too-large | ok | 306 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8540 /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/11-too-large.png | /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/11-too-large.web.png |  |
| 12-binary | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8540 /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/12-binary.png | /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/12-binary.web.png |  |
| 13-light | ok | 101 | - | - |  |
| 14-light-check | ok | 216 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8540 /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/14-editor-light-1440.png | /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/14-editor-light-1440.web.png |  |
| 15-narrow | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8540 /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/15-editor-light-560.png | /tmp/lcx-ui-probe/2026-11-28T01-08-48Z-m3-editor/artifacts/15-editor-light-560.web.png |  |
