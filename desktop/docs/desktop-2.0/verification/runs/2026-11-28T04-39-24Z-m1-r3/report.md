# UI probe report: m1-r3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:35:51Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-39-24-734Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 104 | - | - |  |
| 02-threads | ok | 1523 | - | - |  |
| 03-geometry-dark-1440 | ok | 104 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9219 /tmp/lcx-ui-probe/2026-11-28T04-39-24-734Z/artifacts/03-r3-zh-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-39-24-734Z/artifacts/03-r3-zh-dark-1440.web.png |  |
| 04-drag-zone | ok | 101 | - | - |  |
| 05-drag-inactive | ok | 204 | - | - |  |
| 06-drag-active | ok | 206 | - | - |  |
| 07-tab-press | ok | 101 | - | - |  |
| 08-tab-reorder | ok | 102 | - | - |  |
| 09-cmd-t | ok | 102 | - | - |  |
| 10-cmd-w | ok | 102 | - | - |  |
| 11-narrow-560 | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9219 /tmp/lcx-ui-probe/2026-11-28T04-39-24-734Z/artifacts/11-r3-zh-dark-560.png | /tmp/lcx-ui-probe/2026-11-28T04-39-24-734Z/artifacts/11-r3-zh-dark-560.web.png |  |
| 12-narrow-drag | ok | 101 | - | - |  |
| 13-narrow-moved | ok | 101 | - | - |  |
| 14-light-theme | ok | 102 | - | - |  |
| 15-light-1440 | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9219 /tmp/lcx-ui-probe/2026-11-28T04-39-24-734Z/artifacts/15-r3-zh-light-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-39-24-734Z/artifacts/15-r3-zh-light-1440.web.png |  |
| 16-light-collapsed | ok | 302 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9219 /tmp/lcx-ui-probe/2026-11-28T04-39-24-734Z/artifacts/16-r3-zh-light-1440-collapsed.png | /tmp/lcx-ui-probe/2026-11-28T04-39-24-734Z/artifacts/16-r3-zh-light-1440-collapsed.web.png |  |
