# UI probe report: m4-d1

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-d4-1/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"14591be8e898e14e0da8feaac7569f356e8b95d9-dirty","commitSource":"ldflags","builtAt":"2026-11-28T05:08:10Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-save-point | ok | 536 | - | - |  |
| 03-held-at-point | ok | 3367 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9387 /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/03-held-at-point.png | /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/03-held-at-point.web.png |  |
| 04-open-step-menu | ok | 103 | - | - |  |
| 05-step-menu | ok | 1223 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9387 /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/05-step-menu.png | /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/05-step-menu.web.png |  |
| 06-choose-tool-end | ok | 101 | - | - |  |
| 07-after-tool | ok | 1136 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9387 /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/07-after-tool-step.png | /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/07-after-tool-step.web.png |  |
| 08-stale | ok | 2228 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9387 /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/08-stale.png | /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/08-stale.web.png |  |
| 09-continue | ok | 316 | - | - |  |
| 10-disabled-point | ok | 407 | - | - |  |
| 11-pause-next | ok | 1416 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9387 /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/11-pause-next.png | /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/11-pause-next.web.png |  |
| 12-live-point | ok | 1426 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9387 /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/12-held-at-delivery.png | /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/12-held-at-delivery.web.png |  |
| 13-before-restart | ok | 914 | - | - |  |
| 14-after-restart | ok | 104 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9394 /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/14-after-restart.png | /tmp/lcx-ui-probe/2026-11-28T05-09-51-909Z/artifacts/14-after-restart.web.png |  |
