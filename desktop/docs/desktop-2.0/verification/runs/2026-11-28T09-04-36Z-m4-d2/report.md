# UI probe report: m4-d2

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"5767d03ff8a06fed8988cb682afb4749320ed2a6-dirty","commitSource":"ldflags","builtAt":"2026-11-28T09:00:02Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-grant-card | ok | 518 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10007 /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/02-d2-grant-1440.png | /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/02-d2-grant-1440.web.png |  |
| 03-allow-and-open | ok | 1349 | - | - |  |
| 04-launch-paused | ok | 1134 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10007 /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/04-d2-paused-1440.png | /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/04-d2-paused-1440.web.png |  |
| 05-step-into | ok | 108 | - | - |  |
| 06-step-over | ok | 109 | - | - |  |
| 07-step-out | ok | 108 | - | - |  |
| 08-continue | ok | 103 | - | - |  |
| 09-console-readonly | ok | 310 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10007 /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/09-d2-console-readonly-1440.png | /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/09-d2-console-readonly-1440.web.png |  |
| 10-console-grant-later | ok | 209 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10007 /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/10-d2-console-restart-1440.png | /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/10-d2-console-restart-1440.web.png |  |
| 11-stop-detach | ok | 1234 | - | - |  |
| 12-console-code | ok | 1347 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10007 /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/12-d2-console-code-1440.png | /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/12-d2-console-code-1440.web.png |  |
| 13-stop-terminate | ok | 519 | - | - |  |
| 14-lost-setup | ok | 2762 | - | - |  |
| 15-lost-shown | ok | 208 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10007 /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/15-d2-lost-1440.png | /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/15-d2-lost-1440.web.png |  |
| 16-agent-start | ok | 2522 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10007 /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/16-d2-agent-controls-1440.png | /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/16-d2-agent-controls-1440.web.png |  |
| 17-takeover | ok | 213 | - | - |  |
| 18-agent-refused | ok | 822 | - | - |  |
| 19-agent-point | ok | 731 | - | - |  |
| 20-agent-held | ok | 1439 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10007 /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/20-d2-agents-part-1440.png | /tmp/lcx-ui-probe/2026-11-28T09-04-36-301Z/artifacts/20-d2-agents-part-1440.web.png |  |
| 21-agent-open | ok | 517 | - | - |  |
