# UI probe report: m2-a7

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-a2-7/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"7b23937a5b9418413b031c4c3675fd55188703c1-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:50:24Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T03-51-44-130Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 104 | - | - |  |
| 02-tool-run | ok | 618 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9164 /tmp/lcx-ui-probe/2026-11-28T03-51-44-130Z/artifacts/02-timeline-run.png | /tmp/lcx-ui-probe/2026-11-28T03-51-44-130Z/artifacts/02-timeline-run.web.png |  |
| 03-tool-detail | ok | 103 | - | - |  |
| 04-tool-detail | ok | 105 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9164 /tmp/lcx-ui-probe/2026-11-28T03-51-44-130Z/artifacts/04-timeline-detail.png | /tmp/lcx-ui-probe/2026-11-28T03-51-44-130Z/artifacts/04-timeline-detail.web.png |  |
| 05-pause | ok | 14130 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9164 /tmp/lcx-ui-probe/2026-11-28T03-51-44-130Z/artifacts/05-timeline-paused.png | /tmp/lcx-ui-probe/2026-11-28T03-51-44-130Z/artifacts/05-timeline-paused.web.png |  |
| 06-resume | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9164 /tmp/lcx-ui-probe/2026-11-28T03-51-44-130Z/artifacts/06-timeline-resumed.png | /tmp/lcx-ui-probe/2026-11-28T03-51-44-130Z/artifacts/06-timeline-resumed.web.png |  |
