# UI probe report: m2-a7

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-d4-1/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"14591be8e898e14e0da8feaac7569f356e8b95d9-dirty","commitSource":"ldflags","builtAt":"2026-11-28T05:08:10Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T05-10-30-056Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 105 | - | - |  |
| 02-tool-run | ok | 655 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9396 /tmp/lcx-ui-probe/2026-11-28T05-10-30-056Z/artifacts/02-timeline-run.png | /tmp/lcx-ui-probe/2026-11-28T05-10-30-056Z/artifacts/02-timeline-run.web.png |  |
| 03-tool-detail | ok | 100 | - | - |  |
| 04-tool-detail | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9396 /tmp/lcx-ui-probe/2026-11-28T05-10-30-056Z/artifacts/04-timeline-detail.png | /tmp/lcx-ui-probe/2026-11-28T05-10-30-056Z/artifacts/04-timeline-detail.web.png |  |
| 05-pause | ok | 14005 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9396 /tmp/lcx-ui-probe/2026-11-28T05-10-30-056Z/artifacts/05-timeline-paused.png | /tmp/lcx-ui-probe/2026-11-28T05-10-30-056Z/artifacts/05-timeline-paused.web.png |  |
| 06-resume | ok | 507 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9396 /tmp/lcx-ui-probe/2026-11-28T05-10-30-056Z/artifacts/06-timeline-resumed.png | /tmp/lcx-ui-probe/2026-11-28T05-10-30-056Z/artifacts/06-timeline-resumed.web.png |  |
