# UI probe report: m2-a1b

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:35:51Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-42-46-559Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-sessions | ok | 1217 | - | - |  |
| 03-selected | ok | 1123 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9264 /tmp/lcx-ui-probe/2026-11-28T04-42-46-559Z/artifacts/03-sessions-batch-selected.png | /tmp/lcx-ui-probe/2026-11-28T04-42-46-559Z/artifacts/03-sessions-batch-selected.web.png |  |
| 04-pinned | ok | 102 | - | - |  |
| 05-escaped | ok | 1218 | - | - |  |
| 06-reselected | ok | 1114 | - | - |  |
| 07-archived | ok | 207 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9264 /tmp/lcx-ui-probe/2026-11-28T04-42-46-559Z/artifacts/07-sessions-batch-archived.png | /tmp/lcx-ui-probe/2026-11-28T04-42-46-559Z/artifacts/07-sessions-batch-archived.web.png |  |
| 08-undone | ok | 911 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9264 /tmp/lcx-ui-probe/2026-11-28T04-42-46-559Z/artifacts/08-sessions-batch-undone.png | /tmp/lcx-ui-probe/2026-11-28T04-42-46-559Z/artifacts/08-sessions-batch-undone.web.png |  |
| 09-field-select-all | ok | 102 | - | - |  |
