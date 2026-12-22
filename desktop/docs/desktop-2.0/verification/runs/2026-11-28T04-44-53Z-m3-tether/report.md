# UI probe report: m3-tether

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:35:51Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-44-53-020Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-sessions | ok | 306 | - | - |  |
| 03-open-a | ok | 203 | - | - |  |
| 04-follow | ok | 205 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9311 /tmp/lcx-ui-probe/2026-11-28T04-44-53-020Z/artifacts/04-tether-follow-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-44-53-020Z/artifacts/04-tether-follow-1440.web.png |  |
| 05-terminal | ok | 102 | - | - |  |
| 06-marker | ok | 210 | - | - |  |
| 07-menu | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9311 /tmp/lcx-ui-probe/2026-11-28T04-44-53-020Z/artifacts/07-tether-menu-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-44-53-020Z/artifacts/07-tether-menu-1440.web.png |  |
| 08-pinned | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9311 /tmp/lcx-ui-probe/2026-11-28T04-44-53-020Z/artifacts/08-tether-pinned-project-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-44-53-020Z/artifacts/08-tether-pinned-project-1440.web.png |  |
| 09-pin-a | ok | 1218 | - | - |  |
| 10-after-restart | ok | 204 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9320 /tmp/lcx-ui-probe/2026-11-28T04-44-53-020Z/artifacts/10-tether-after-restart-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-44-53-020Z/artifacts/10-tether-after-restart-1440.web.png |  |
