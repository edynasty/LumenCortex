# UI probe report: m1-s3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"56f218c19c2fae9f17959413ce15a1c54c88a36a","commitSource":"ldflags","builtAt":"2026-11-27T12:21:45Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-runs | ok | 303 | - | - |  |
| 03-ide-front | ok | 1211 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7310 /tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z/artifacts/03-s3-ide-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z/artifacts/03-s3-ide-dark-1440.web.png |  |
| 04-ide-drag | ok | 1209 | - | - |  |
| 05-editor | ok | 1207 | - | - |  |
| 06-cmd-w | ok | 101 | - | - |  |
| 07-reopen | ok | 101 | - | - |  |
| 08-scm | ok | 1212 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7310 /tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z/artifacts/08-s3-ide-scm-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z/artifacts/08-s3-ide-scm-dark-1440.web.png |  |
| 09-terminal | ok | 2426 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7310 /tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z/artifacts/09-s3-ide-terminal-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z/artifacts/09-s3-ide-terminal-dark-1440.web.png |  |
| 10-agents-back | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7310 /tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z/artifacts/10-s3-agents-back-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z/artifacts/10-s3-agents-back-dark-1440.web.png |  |
| 11-ide-narrow | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7310 /tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z/artifacts/11-s3-ide-dark-560.png | /tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z/artifacts/11-s3-ide-dark-560.web.png |  |
| 12-before-restart | ok | 811 | - | - |  |
| 13-after-restart | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7317 /tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z/artifacts/13-s3-ide-light-1440-restored.png | /tmp/lcx-ui-probe/2026-11-27T12-23-48-169Z/artifacts/13-s3-ide-light-1440-restored.web.png |  |
