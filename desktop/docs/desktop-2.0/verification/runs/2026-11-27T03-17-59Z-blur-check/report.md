# UI probe report: blur-check

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"18d1072ab27b27a172941e08a73b71e09f69564e","commitSource":"ldflags","builtAt":"2026-11-27T03:12:38Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T03-17-59-545Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-threads | ok | 805 | - | - |  |
| 03-palette | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5348 /tmp/lcx-ui-probe/2026-11-27T03-17-59-545Z/artifacts/03-palette-query.png | /tmp/lcx-ui-probe/2026-11-27T03-17-59-545Z/artifacts/03-palette-query.web.png |  |
| 04-palette-closed | ok | 102 | - | - |  |
| 05-go-to-file | ok | 302 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5348 /tmp/lcx-ui-probe/2026-11-27T03-17-59-545Z/artifacts/05-go-to-file.png | /tmp/lcx-ui-probe/2026-11-27T03-17-59-545Z/artifacts/05-go-to-file.web.png |  |
| 06-no-blur | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5348 /tmp/lcx-ui-probe/2026-11-27T03-17-59-545Z/artifacts/06-no-blur.png | /tmp/lcx-ui-probe/2026-11-27T03-17-59-545Z/artifacts/06-no-blur.web.png |  |
