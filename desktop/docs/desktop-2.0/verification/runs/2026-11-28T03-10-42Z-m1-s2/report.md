# UI probe report: m1-s2

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-welcome-settings-sheet | ok | 407 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8983 /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/01-welcome-settings-sheet.png | /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/01-welcome-settings-sheet.web.png |  |
| 02-open-project | ok | 103 | - | - |  |
| 03-project-open | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8983 /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/03-project-open.png | /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/03-project-open.web.png |  |
| 04-settings-tab | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8983 /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/04-settings-tab.png | /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/04-settings-tab.web.png |  |
| 05-pane-history | ok | 306 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8983 /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/05-models-then-back.png | /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/05-models-then-back.web.png |  |
| 06-shortcuts-pane | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8983 /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/06-shortcuts-pane.png | /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/06-shortcuts-pane.web.png |  |
| 07-close-reopen | ok | 309 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8983 /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/07-reopened.png | /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/07-reopened.web.png |  |
| 08-narrow | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8983 /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/08-narrow-560.png | /tmp/lcx-a7-reg/2026-11-28T03-10-42Z-m1-s2/artifacts/08-narrow-560.web.png |  |
