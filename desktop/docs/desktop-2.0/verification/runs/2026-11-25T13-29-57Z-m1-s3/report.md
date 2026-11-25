# UI probe report: m1-s3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"9c6fd5dd57c4b0cfe5bf7425e37d43bd78bac1f1","commitSource":"ldflags","builtAt":"2026-11-25T13:29:13Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 106 | - | - |  |
| 02-runs | ok | 948 | - | - |  |
| 03-ide-front | ok | 1314 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49330 /tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z/artifacts/03-s3-ide-dark-1440.png | /tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z/artifacts/03-s3-ide-dark-1440.web.png |  |
| 04-ide-drag | ok | 1316 | - | - |  |
| 05-editor | ok | 1110 | - | - |  |
| 06-cmd-w | ok | 102 | - | - |  |
| 07-reopen | ok | 101 | - | - |  |
| 08-scm | ok | 1180 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49330 /tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z/artifacts/08-s3-ide-scm-dark-1440.png | /tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z/artifacts/08-s3-ide-scm-dark-1440.web.png |  |
| 09-terminal | ok | 1614 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49330 /tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z/artifacts/09-s3-ide-terminal-dark-1440.png | /tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z/artifacts/09-s3-ide-terminal-dark-1440.web.png |  |
| 10-agents-back | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49330 /tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z/artifacts/10-s3-agents-back-dark-1440.png | /tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z/artifacts/10-s3-agents-back-dark-1440.web.png |  |
| 11-ide-narrow | ok | 408 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49330 /tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z/artifacts/11-s3-ide-dark-560.png | /tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z/artifacts/11-s3-ide-dark-560.web.png |  |
| 12-before-restart | ok | 860 | - | - |  |
| 13-after-restart | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49363 /tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z/artifacts/13-s3-ide-light-1440-restored.png | /tmp/lcx-ui-probe/2026-11-25T13-29-57-159Z/artifacts/13-s3-ide-light-1440-restored.web.png |  |
