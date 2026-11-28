# UI probe report: m2-a1b

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-13-11Z-m2-a1b`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-sessions | ok | 1322 | - | - |  |
| 03-selected | ok | 1121 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9009 /tmp/lcx-a7-reg/2026-11-28T03-13-11Z-m2-a1b/artifacts/03-sessions-batch-selected.png | /tmp/lcx-a7-reg/2026-11-28T03-13-11Z-m2-a1b/artifacts/03-sessions-batch-selected.web.png |  |
| 04-pinned | ok | 101 | - | - |  |
| 05-escaped | ok | 1218 | - | - |  |
| 06-reselected | ok | 1219 | - | - |  |
| 07-archived | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9009 /tmp/lcx-a7-reg/2026-11-28T03-13-11Z-m2-a1b/artifacts/07-sessions-batch-archived.png | /tmp/lcx-a7-reg/2026-11-28T03-13-11Z-m2-a1b/artifacts/07-sessions-batch-archived.web.png |  |
| 08-undone | ok | 917 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9009 /tmp/lcx-a7-reg/2026-11-28T03-13-11Z-m2-a1b/artifacts/08-sessions-batch-undone.png | /tmp/lcx-a7-reg/2026-11-28T03-13-11Z-m2-a1b/artifacts/08-sessions-batch-undone.web.png |  |
| 09-field-select-all | ok | 106 | - | - |  |
