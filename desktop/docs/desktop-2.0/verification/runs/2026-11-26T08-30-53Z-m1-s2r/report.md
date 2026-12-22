# UI probe report: m1-s2r

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"48eec47ef93573812c5ebc819f12a27ac80dc231","commitSource":"ldflags","builtAt":"2026-11-26T08:22:56Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-cmd-comma | ok | 202 | - | - |  |
| 03-settings-tab | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l3654 /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/03-settings-tab.png | /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/03-settings-tab.web.png |  |
| 04-search | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l3654 /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/04-search-results.png | /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/04-search-results.web.png |  |
| 05-located | ok | 1713 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l3654 /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/05-located.png | /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/05-located.web.png |  |
| 06-query | ok | 102 | - | - |  |
| 07-escape | ok | 100 | - | - |  |
| 08-agents-pane | ok | 405 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l3654 /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/08-agents-pane.png | /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/08-agents-pane.web.png |  |
| 09-plugins-pane | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l3654 /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/09-plugins-pane.png | /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/09-plugins-pane.web.png |  |
| 10-dark | ok | 302 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l3654 /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/10-general-dark.png | /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/10-general-dark.web.png |  |
| 11-narrow | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l3654 /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/11-narrow-560.png | /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/11-narrow-560.web.png |  |
| 12-draft | ok | 404 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l3654 /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/12-draft-unsaved.png | /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/12-draft-unsaved.web.png |  |
| 13-closed | ok | 101 | - | - |  |
| 14-reopened | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l3654 /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/14-draft-reopened.png | /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/14-draft-reopened.web.png |  |
| 15-ide | ok | 102 | - | - |  |
| 16-ide-settings | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l3654 /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/16-draft-ide.png | /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/16-draft-ide.web.png |  |
| 17-discard | ok | 302 | - | - |  |
| 18-pane-kept | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l3654 /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/18-pane-kept.png | /tmp/lcx-ui-probe/2026-11-26T08-30-53-171Z/artifacts/18-pane-kept.web.png |  |
