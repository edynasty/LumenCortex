# UI probe report: m1-s2r

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"d863c3f490b5859d6d736b920aa89dcd88a430b0-dirty","commitSource":"ldflags","builtAt":"2026-11-27T17:23:11Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-cmd-comma | ok | 104 | - | - |  |
| 03-settings-tab | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/03-settings-tab.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/03-settings-tab.web.png |  |
| 04-search | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/04-search-results.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/04-search-results.web.png |  |
| 05-located | ok | 1720 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/05-located.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/05-located.web.png |  |
| 06-query | ok | 202 | - | - |  |
| 07-escape | ok | 101 | - | - |  |
| 08-agents-pane | ok | 505 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/08-agents-pane.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/08-agents-pane.web.png |  |
| 09-plugins-pane | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/09-plugins-pane.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/09-plugins-pane.web.png |  |
| 10-dark | ok | 405 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/10-general-dark.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/10-general-dark.web.png |  |
| 11-narrow | ok | 404 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/11-narrow-560.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/11-narrow-560.web.png |  |
| 12-draft | ok | 303 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/12-draft-unsaved.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/12-draft-unsaved.web.png |  |
| 13-closed | ok | 102 | - | - |  |
| 14-reopened | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/14-draft-reopened.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/14-draft-reopened.web.png |  |
| 15-ide | ok | 102 | - | - |  |
| 16-ide-settings | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/16-draft-ide.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/16-draft-ide.web.png |  |
| 17-discard | ok | 203 | - | - |  |
| 18-pane-kept | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/18-pane-kept.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/18-pane-kept.web.png |  |
| 19-model-draft | ok | 403 | - | - |  |
| 20-model-closed | ok | 202 | - | - |  |
| 21-model-reopened | ok | 404 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/21-model-reopened.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/21-model-reopened.web.png |  |
| 22-model-cancel | ok | 202 | - | - |  |
| 23-edit-hides-key | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/23-provider-edit.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/23-provider-edit.web.png |  |
| 24-pane-result | ok | 205 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8152 /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/24-pane-result.png | /tmp/lcx-ui-probe/2026-11-27T17-24-53-239Z/artifacts/24-pane-result.web.png |  |
