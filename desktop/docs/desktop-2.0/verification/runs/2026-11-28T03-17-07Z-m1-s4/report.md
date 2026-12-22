# UI probe report: m1-s4

- result: **fail**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-threads | ok | 1621 | - | - |  |
| 03-palette | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9079 /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/03-palette-query.png | /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/03-palette-query.web.png |  |
| 04-palette-closed | ok | 203 | - | - |  |
| 05-go-to-file | ok | 306 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9079 /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/05-go-to-file.png | /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/05-go-to-file.web.png |  |
| 06-ide-editor | ok | 611 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9079 /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/06-ide-editor.png | /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/06-ide-editor.web.png |  |
| 07-f6 | ok | 102 | - | - |  |
| 08-reset-layout | ok | 307 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9079 /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/08-reset-layout.png | /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/08-reset-layout.web.png |  |
| 09-agents-820 | ok | 406 | - | - |  |
| 10-all-tabs | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9079 /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/10-all-tabs-820.png | /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/10-all-tabs-820.web.png |  |
| 11-all-tabs-picked | ok | 203 | - | - |  |
| 12-all-tabs-again | ok | 102 | - | - |  |
| 13-width-lock | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9079 /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/13-width-lock-820.png | /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/13-width-lock-820.web.png |  |
| 14-width-lock-real | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9079 /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/14-width-lock-real.png | /tmp/lcx-a7-reg/2026-11-28T03-17-07Z-m1-s4/artifacts/14-width-lock-real.web.png |  |
| 15-all-tabs-running | ok | 1321 | - | - |  |
| 16-all-tabs-arrows | ok | 1114 | - | - |  |
| 17-all-tabs-rerender | FAIL | 7196 | - | - | timed out waiting for the run's reply grew behind the list |
