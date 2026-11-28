# UI probe report: m1-s3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"32c2fc65359f01958d2995dd77ac5bdb84236e55-dirty","commitSource":"ldflags","builtAt":"2026-11-28T11:07:21Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 104 | - | - |  |
| 02-runs | ok | 409 | - | - |  |
| 03-ide-front | ok | 1220 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10378 /tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z/artifacts/03-s3-ide-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z/artifacts/03-s3-ide-dark-1440.web.png |  |
| 04-ide-drag | ok | 1130 | - | - |  |
| 05-editor | ok | 1138 | - | - |  |
| 06-cmd-w | ok | 101 | - | - |  |
| 07-reopen | ok | 102 | - | - |  |
| 08-scm | ok | 1226 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10378 /tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z/artifacts/08-s3-ide-scm-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z/artifacts/08-s3-ide-scm-dark-1440.web.png |  |
| 09-terminal | ok | 2434 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10378 /tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z/artifacts/09-s3-ide-terminal-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z/artifacts/09-s3-ide-terminal-dark-1440.web.png |  |
| 10-agents-back | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10378 /tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z/artifacts/10-s3-agents-back-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z/artifacts/10-s3-agents-back-dark-1440.web.png |  |
| 11-ide-narrow | ok | 405 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10378 /tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z/artifacts/11-s3-ide-dark-560.png | /tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z/artifacts/11-s3-ide-dark-560.web.png |  |
| 12-before-restart | ok | 810 | - | - |  |
| 13-after-restart | ok | 204 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10384 /tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z/artifacts/13-s3-ide-light-1440-restored.png | /tmp/lcx-ui-probe/2026-11-28T11-10-22-628Z/artifacts/13-s3-ide-light-1440-restored.web.png |  |
