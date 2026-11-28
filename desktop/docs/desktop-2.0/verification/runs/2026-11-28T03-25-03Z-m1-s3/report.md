# UI probe report: m1-s3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"5389396f39525c3d74bce73307d9faa8dbc51ad1-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:23:52Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-runs | ok | 406 | - | - |  |
| 03-ide-front | ok | 1221 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9143 /tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3/artifacts/03-s3-ide-dark-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3/artifacts/03-s3-ide-dark-1440.web.png |  |
| 04-ide-drag | ok | 1119 | - | - |  |
| 05-editor | ok | 1225 | - | - |  |
| 06-cmd-w | ok | 103 | - | - |  |
| 07-reopen | ok | 103 | - | - |  |
| 08-scm | ok | 1218 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9143 /tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3/artifacts/08-s3-ide-scm-dark-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3/artifacts/08-s3-ide-scm-dark-1440.web.png |  |
| 09-terminal | ok | 2433 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9143 /tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3/artifacts/09-s3-ide-terminal-dark-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3/artifacts/09-s3-ide-terminal-dark-1440.web.png |  |
| 10-agents-back | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9143 /tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3/artifacts/10-s3-agents-back-dark-1440.png | /tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3/artifacts/10-s3-agents-back-dark-1440.web.png |  |
| 11-ide-narrow | ok | 307 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9143 /tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3/artifacts/11-s3-ide-dark-560.png | /tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3/artifacts/11-s3-ide-dark-560.web.png |  |
| 12-before-restart | ok | 811 | - | - |  |
| 13-after-restart | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9150 /tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3/artifacts/13-s3-ide-light-1440-restored.png | /tmp/lcx-a7-reg/2026-11-28T03-25-03Z-m1-s3/artifacts/13-s3-ide-light-1440-restored.web.png |  |
