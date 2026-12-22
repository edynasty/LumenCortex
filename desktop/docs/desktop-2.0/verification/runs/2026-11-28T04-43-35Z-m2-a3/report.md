# UI probe report: m2-a3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:35:51Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-43-35-472Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-gated-session | ok | 203 | - | - |  |
| 03-board-gate | ok | 407 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9282 /tmp/lcx-ui-probe/2026-11-28T04-43-35-472Z/artifacts/03-board-gate.png | /tmp/lcx-ui-probe/2026-11-28T04-43-35-472Z/artifacts/03-board-gate.web.png |  |
| 04-ide-badge | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9282 /tmp/lcx-ui-probe/2026-11-28T04-43-35-472Z/artifacts/04-ide-badge.png | /tmp/lcx-ui-probe/2026-11-28T04-43-35-472Z/artifacts/04-ide-badge.web.png |  |
| 05-inbox-open | ok | 104 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9282 /tmp/lcx-ui-probe/2026-11-28T04-43-35-472Z/artifacts/05-inbox-open.png | /tmp/lcx-ui-probe/2026-11-28T04-43-35-472Z/artifacts/05-inbox-open.web.png |  |
| 06-approved | ok | 100 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9282 /tmp/lcx-ui-probe/2026-11-28T04-43-35-472Z/artifacts/06-inbox-approved.png | /tmp/lcx-ui-probe/2026-11-28T04-43-35-472Z/artifacts/06-inbox-approved.web.png |  |
| 07-agents-agree | ok | 407 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9282 /tmp/lcx-ui-probe/2026-11-28T04-43-35-472Z/artifacts/07-agents-after.png | /tmp/lcx-ui-probe/2026-11-28T04-43-35-472Z/artifacts/07-agents-after.web.png |  |
