# UI probe report: m4-d2

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"1effe07c04063eb4123863a1805bbca0dab98ba7-dirty","commitSource":"ldflags","builtAt":"2026-11-28T10:04:25Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 104 | - | - |  |
| 02-grant-card | ok | 1019 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10118 /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/02-d2-grant-1440.png | /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/02-d2-grant-1440.web.png |  |
| 03-allow-and-open | ok | 1265 | - | - |  |
| 04-launch-paused | ok | 1440 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10118 /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/04-d2-paused-1440.png | /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/04-d2-paused-1440.web.png |  |
| 05-step-into | ok | 102 | - | - |  |
| 06-step-over | ok | 120 | - | - |  |
| 07-step-out | ok | 103 | - | - |  |
| 08-continue | ok | 101 | - | - |  |
| 09-console-readonly | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10118 /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/09-d2-console-readonly-1440.png | /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/09-d2-console-readonly-1440.web.png |  |
| 10-console-grant-later | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10118 /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/10-d2-console-restart-1440.png | /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/10-d2-console-restart-1440.web.png |  |
| 11-stop-detach | ok | 1123 | - | - |  |
| 12-console-code | ok | 1977 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10118 /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/12-d2-console-code-1440.png | /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/12-d2-console-code-1440.web.png |  |
| 13-stop-terminate | ok | 636 | - | - |  |
| 14-lost-setup | ok | 3013 | - | - |  |
| 15-lost-shown | ok | 206 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10118 /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/15-d2-lost-1440.png | /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/15-d2-lost-1440.web.png |  |
| 16-agent-start | ok | 3033 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10118 /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/16-d2-agent-controls-1440.png | /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/16-d2-agent-controls-1440.web.png |  |
| 17-takeover | ok | 204 | - | - |  |
| 18-agent-refused | ok | 818 | - | - |  |
| 19-agent-point | ok | 638 | - | - |  |
| 20-agent-held | ok | 1607 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10118 /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/20-d2-agents-part-1440.png | /tmp/lcx-ui-probe/2026-11-28T10-06-46-534Z/artifacts/20-d2-agents-part-1440.web.png |  |
| 21-agent-open | ok | 513 | - | - |  |
