# UI probe report: m2-a7

- result: **fail**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:32:39Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-33-54-141Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-tool-run | ok | 507 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9189 /tmp/lcx-ui-probe/2026-11-28T04-33-54-141Z/artifacts/02-timeline-run.png | /tmp/lcx-ui-probe/2026-11-28T04-33-54-141Z/artifacts/02-timeline-run.web.png |  |
| 03-tool-detail | ok | 101 | - | - |  |
| 04-tool-detail | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9189 /tmp/lcx-ui-probe/2026-11-28T04-33-54-141Z/artifacts/04-timeline-detail.png | /tmp/lcx-ui-probe/2026-11-28T04-33-54-141Z/artifacts/04-timeline-detail.web.png |  |
| 05-pause | FAIL | 15341 | - | - | timed out waiting for detail follows |
