# UI probe report: m2-a4

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:35:51Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-43-48-121Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 106 | - | - |  |
| 02-sessions | ok | 305 | - | - |  |
| 03-pin-a | ok | 410 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9289 /tmp/lcx-ui-probe/2026-11-28T04-43-48-121Z/artifacts/03-pin-a.png | /tmp/lcx-ui-probe/2026-11-28T04-43-48-121Z/artifacts/03-pin-a.web.png |  |
| 04-b-in-front | ok | 312 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9289 /tmp/lcx-ui-probe/2026-11-28T04-43-48-121Z/artifacts/04-pinned-b-in-front.png | /tmp/lcx-ui-probe/2026-11-28T04-43-48-121Z/artifacts/04-pinned-b-in-front.web.png |  |
| 05-before-restart | ok | 713 | - | - |  |
| 06-after-restart | ok | 1317 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9296 /tmp/lcx-ui-probe/2026-11-28T04-43-48-121Z/artifacts/06-after-restart.png | /tmp/lcx-ui-probe/2026-11-28T04-43-48-121Z/artifacts/06-after-restart.web.png |  |
