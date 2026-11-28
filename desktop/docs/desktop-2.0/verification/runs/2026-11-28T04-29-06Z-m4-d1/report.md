# UI probe report: m4-d1

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:28:15Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-save-point | ok | 514 | - | - |  |
| 03-held-at-point | ok | 3384 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9171 /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/03-held-at-point.png | /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/03-held-at-point.web.png |  |
| 04-open-step-menu | ok | 102 | - | - |  |
| 05-step-menu | ok | 1214 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9171 /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/05-step-menu.png | /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/05-step-menu.web.png |  |
| 06-choose-tool-end | ok | 102 | - | - |  |
| 07-after-tool | ok | 1121 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9171 /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/07-after-tool-step.png | /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/07-after-tool-step.web.png |  |
| 08-stale | ok | 2243 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9171 /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/08-stale.png | /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/08-stale.web.png |  |
| 09-continue | ok | 412 | - | - |  |
| 10-disabled-point | ok | 424 | - | - |  |
| 11-pause-next | ok | 1422 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9171 /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/11-pause-next.png | /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/11-pause-next.web.png |  |
| 12-live-point | ok | 1315 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9171 /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/12-held-at-delivery.png | /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/12-held-at-delivery.web.png |  |
| 13-before-restart | ok | 1016 | - | - |  |
| 14-after-restart | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9178 /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/14-after-restart.png | /tmp/lcx-ui-probe/2026-11-28T04-29-06-297Z/artifacts/14-after-restart.web.png |  |
