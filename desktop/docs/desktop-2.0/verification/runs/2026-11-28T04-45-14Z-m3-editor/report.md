# UI probe report: m3-editor

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:35:51Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-before | ok | 102 | - | - |  |
| 03-open-file | ok | 912 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9322 /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/03-editor-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/03-editor-dark-1440.web.png |  |
| 04-change-on-disk | ok | 208 | - | - |  |
| 05-fresh | ok | 202 | - | - |  |
| 06-read-only | ok | 104 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9322 /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/06-read-only-hint.png | /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/06-read-only-hint.web.png |  |
| 07-find | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9322 /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/07-find.png | /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/07-find.web.png |  |
| 08-ask | ok | 102 | - | - |  |
| 09-close | ok | 101 | - | - |  |
| 10-problems | ok | 507 | - | - |  |
| 11-too-large | ok | 305 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9322 /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/11-too-large.png | /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/11-too-large.web.png |  |
| 12-binary | ok | 307 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9322 /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/12-binary.png | /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/12-binary.web.png |  |
| 13-light | ok | 102 | - | - |  |
| 14-light-check | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9322 /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/14-editor-light-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/14-editor-light-1440.web.png |  |
| 15-narrow | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9322 /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/15-editor-light-560.png | /tmp/lcx-ui-probe/2026-11-28T04-45-14-255Z/artifacts/15-editor-light-560.web.png |  |
