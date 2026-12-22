# UI probe report: m1-s3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:35:51Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-runs | ok | 404 | - | - |  |
| 03-ide-front | ok | 1224 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9232 /tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z/artifacts/03-s3-ide-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z/artifacts/03-s3-ide-dark-1440.web.png |  |
| 04-ide-drag | ok | 1224 | - | - |  |
| 05-editor | ok | 1121 | - | - |  |
| 06-cmd-w | ok | 104 | - | - |  |
| 07-reopen | ok | 102 | - | - |  |
| 08-scm | ok | 1220 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9232 /tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z/artifacts/08-s3-ide-scm-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z/artifacts/08-s3-ide-scm-dark-1440.web.png |  |
| 09-terminal | ok | 2436 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9232 /tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z/artifacts/09-s3-ide-terminal-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z/artifacts/09-s3-ide-terminal-dark-1440.web.png |  |
| 10-agents-back | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9232 /tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z/artifacts/10-s3-agents-back-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z/artifacts/10-s3-agents-back-dark-1440.web.png |  |
| 11-ide-narrow | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9232 /tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z/artifacts/11-s3-ide-dark-560.png | /tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z/artifacts/11-s3-ide-dark-560.web.png |  |
| 12-before-restart | ok | 812 | - | - |  |
| 13-after-restart | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9239 /tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z/artifacts/13-s3-ide-light-1440-restored.png | /tmp/lcx-ui-probe/2026-11-28T04-40-20-657Z/artifacts/13-s3-ide-light-1440-restored.web.png |  |
