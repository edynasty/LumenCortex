# UI probe report: m1-s3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-runs | ok | 403 | - | - |  |
| 03-ide-front | ok | 1218 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8965 /tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3/artifacts/03-s3-ide-dark-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3/artifacts/03-s3-ide-dark-1440.web.png |  |
| 04-ide-drag | ok | 1225 | - | - |  |
| 05-editor | ok | 1222 | - | - |  |
| 06-cmd-w | ok | 100 | - | - |  |
| 07-reopen | ok | 103 | - | - |  |
| 08-scm | ok | 1318 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8965 /tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3/artifacts/08-s3-ide-scm-dark-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3/artifacts/08-s3-ide-scm-dark-1440.web.png |  |
| 09-terminal | ok | 2438 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8965 /tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3/artifacts/09-s3-ide-terminal-dark-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3/artifacts/09-s3-ide-terminal-dark-1440.web.png |  |
| 10-agents-back | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8965 /tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3/artifacts/10-s3-agents-back-dark-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3/artifacts/10-s3-agents-back-dark-1440.web.png |  |
| 11-ide-narrow | ok | 405 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8965 /tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3/artifacts/11-s3-ide-dark-560.png | /tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3/artifacts/11-s3-ide-dark-560.web.png |  |
| 12-before-restart | ok | 817 | - | - |  |
| 13-after-restart | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8972 /tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3/artifacts/13-s3-ide-light-1440-restored.png | /tmp/lcx-a7-reg/2026-11-28T03-09-37Z-m1-s3/artifacts/13-s3-ide-light-1440-restored.web.png |  |
