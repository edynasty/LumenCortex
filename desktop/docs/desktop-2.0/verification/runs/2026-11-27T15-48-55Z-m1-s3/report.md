# UI probe report: m1-s3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"9f43d04b19a1d99b7d2075eca3560f1591969cbd-dirty","commitSource":"ldflags","builtAt":"2026-11-27T15:41:00Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-runs | ok | 305 | - | - |  |
| 03-ide-front | ok | 1210 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7861 /tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z/artifacts/03-s3-ide-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z/artifacts/03-s3-ide-dark-1440.web.png |  |
| 04-ide-drag | ok | 1113 | - | - |  |
| 05-editor | ok | 1113 | - | - |  |
| 06-cmd-w | ok | 101 | - | - |  |
| 07-reopen | ok | 101 | - | - |  |
| 08-scm | ok | 1214 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7861 /tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z/artifacts/08-s3-ide-scm-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z/artifacts/08-s3-ide-scm-dark-1440.web.png |  |
| 09-terminal | ok | 2426 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7861 /tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z/artifacts/09-s3-ide-terminal-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z/artifacts/09-s3-ide-terminal-dark-1440.web.png |  |
| 10-agents-back | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7861 /tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z/artifacts/10-s3-agents-back-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z/artifacts/10-s3-agents-back-dark-1440.web.png |  |
| 11-ide-narrow | ok | 404 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7861 /tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z/artifacts/11-s3-ide-dark-560.png | /tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z/artifacts/11-s3-ide-dark-560.web.png |  |
| 12-before-restart | ok | 907 | - | - |  |
| 13-after-restart | ok | 107 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l7867 /tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z/artifacts/13-s3-ide-light-1440-restored.png | /tmp/lcx-ui-probe/2026-11-27T15-48-55-401Z/artifacts/13-s3-ide-light-1440-restored.web.png |  |
