# UI probe report: m1-s2

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:35:51Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-welcome-settings-sheet | ok | 410 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9228 /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/01-welcome-settings-sheet.png | /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/01-welcome-settings-sheet.web.png |  |
| 02-open-project | ok | 104 | - | - |  |
| 03-project-open | ok | 104 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9228 /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/03-project-open.png | /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/03-project-open.web.png |  |
| 04-settings-tab | ok | 306 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9228 /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/04-settings-tab.png | /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/04-settings-tab.web.png |  |
| 05-pane-history | ok | 408 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9228 /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/05-models-then-back.png | /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/05-models-then-back.web.png |  |
| 06-shortcuts-pane | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9228 /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/06-shortcuts-pane.png | /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/06-shortcuts-pane.web.png |  |
| 07-close-reopen | ok | 307 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9228 /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/07-reopened.png | /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/07-reopened.web.png |  |
| 08-narrow | ok | 408 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9228 /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/08-narrow-560.png | /tmp/lcx-ui-probe/2026-11-28T04-39-49-356Z/artifacts/08-narrow-560.web.png |  |
