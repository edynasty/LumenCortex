# UI probe report: m1-s2r

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"18d1072ab27b27a172941e08a73b71e09f69564e","commitSource":"ldflags","builtAt":"2026-11-27T03:12:38Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-cmd-comma | ok | 103 | - | - |  |
| 03-settings-tab | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/03-settings-tab.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/03-settings-tab.web.png |  |
| 04-search | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/04-search-results.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/04-search-results.web.png |  |
| 05-located | ok | 1717 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/05-located.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/05-located.web.png |  |
| 06-query | ok | 202 | - | - |  |
| 07-escape | ok | 101 | - | - |  |
| 08-agents-pane | ok | 506 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/08-agents-pane.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/08-agents-pane.web.png |  |
| 09-plugins-pane | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/09-plugins-pane.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/09-plugins-pane.web.png |  |
| 10-dark | ok | 404 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/10-general-dark.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/10-general-dark.web.png |  |
| 11-narrow | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/11-narrow-560.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/11-narrow-560.web.png |  |
| 12-draft | ok | 303 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/12-draft-unsaved.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/12-draft-unsaved.web.png |  |
| 13-closed | ok | 100 | - | - |  |
| 14-reopened | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/14-draft-reopened.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/14-draft-reopened.web.png |  |
| 15-ide | ok | 102 | - | - |  |
| 16-ide-settings | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/16-draft-ide.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/16-draft-ide.web.png |  |
| 17-discard | ok | 302 | - | - |  |
| 18-pane-kept | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/18-pane-kept.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/18-pane-kept.web.png |  |
| 19-model-draft | ok | 404 | - | - |  |
| 20-model-closed | ok | 204 | - | - |  |
| 21-model-reopened | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/21-model-reopened.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/21-model-reopened.web.png |  |
| 22-model-cancel | ok | 202 | - | - |  |
| 23-edit-hides-key | ok | 204 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/23-provider-edit.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/23-provider-edit.web.png |  |
| 24-pane-result | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l5350 /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/24-pane-result.png | /tmp/lcx-ui-probe/2026-11-27T03-27-12-382Z/artifacts/24-pane-result.web.png |  |
