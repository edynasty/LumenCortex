# UI probe report: m1-s2r

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-cmd-comma | ok | 202 | - | - |  |
| 03-settings-tab | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/03-settings-tab.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/03-settings-tab.web.png |  |
| 04-search | ok | 206 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/04-search-results.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/04-search-results.web.png |  |
| 05-located | ok | 1742 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/05-located.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/05-located.web.png |  |
| 06-query | ok | 102 | - | - |  |
| 07-escape | ok | 102 | - | - |  |
| 08-agents-pane | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/08-agents-pane.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/08-agents-pane.web.png |  |
| 09-plugins-pane | ok | 104 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/09-plugins-pane.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/09-plugins-pane.web.png |  |
| 10-dark | ok | 306 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/10-general-dark.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/10-general-dark.web.png |  |
| 11-narrow | ok | 317 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/11-narrow-560.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/11-narrow-560.web.png |  |
| 12-draft | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/12-draft-unsaved.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/12-draft-unsaved.web.png |  |
| 13-closed | ok | 104 | - | - |  |
| 14-reopened | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/14-draft-reopened.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/14-draft-reopened.web.png |  |
| 15-ide | ok | 103 | - | - |  |
| 16-ide-settings | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/16-draft-ide.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/16-draft-ide.web.png |  |
| 17-discard | ok | 203 | - | - |  |
| 18-pane-kept | ok | 206 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/18-pane-kept.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/18-pane-kept.web.png |  |
| 19-model-draft | ok | 415 | - | - |  |
| 20-model-closed | ok | 202 | - | - |  |
| 21-model-reopened | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/21-model-reopened.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/21-model-reopened.web.png |  |
| 22-model-cancel | ok | 201 | - | - |  |
| 23-edit-hides-key | ok | 201 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/23-provider-edit.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/23-provider-edit.web.png |  |
| 24-pane-result | ok | 204 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8985 /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/24-pane-result.png | /tmp/lcx-a7-reg/2026-11-28T03-10-54Z-m1-s2r/artifacts/24-pane-result.web.png |  |
