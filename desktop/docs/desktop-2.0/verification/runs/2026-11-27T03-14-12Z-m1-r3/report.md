# UI probe report: m1-r3

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"18d1072ab27b27a172941e08a73b71e09f69564e","commitSource":"ldflags","builtAt":"2026-11-27T03:12:38Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T03-14-12-366Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-threads | ok | 813 | - | - |  |
| 03-geometry-dark-1440 | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5305 /tmp/lcx-ui-probe/2026-11-27T03-14-12-366Z/artifacts/03-r3-zh-dark-1440.png | /tmp/lcx-ui-probe/2026-11-27T03-14-12-366Z/artifacts/03-r3-zh-dark-1440.web.png |  |
| 04-drag-zone | ok | 102 | - | - |  |
| 05-drag-inactive | ok | 102 | - | - |  |
| 06-drag-active | ok | 203 | - | - |  |
| 07-tab-press | ok | 202 | - | - |  |
| 08-tab-reorder | ok | 102 | - | - |  |
| 09-cmd-t | ok | 203 | - | - |  |
| 10-cmd-w | ok | 101 | - | - |  |
| 11-narrow-560 | ok | 404 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5305 /tmp/lcx-ui-probe/2026-11-27T03-14-12-366Z/artifacts/11-r3-zh-dark-560.png | /tmp/lcx-ui-probe/2026-11-27T03-14-12-366Z/artifacts/11-r3-zh-dark-560.web.png |  |
| 12-narrow-drag | ok | 101 | - | - |  |
| 13-narrow-moved | ok | 101 | - | - |  |
| 14-light-theme | ok | 101 | - | - |  |
| 15-light-1440 | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5305 /tmp/lcx-ui-probe/2026-11-27T03-14-12-366Z/artifacts/15-r3-zh-light-1440.png | /tmp/lcx-ui-probe/2026-11-27T03-14-12-366Z/artifacts/15-r3-zh-light-1440.web.png |  |
| 16-light-collapsed | ok | 404 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5305 /tmp/lcx-ui-probe/2026-11-27T03-14-12-366Z/artifacts/16-r3-zh-light-1440-collapsed.png | /tmp/lcx-ui-probe/2026-11-27T03-14-12-366Z/artifacts/16-r3-zh-light-1440-collapsed.web.png |  |
