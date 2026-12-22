# UI probe report: m2-a5

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"32c2fc65359f01958d2995dd77ac5bdb84236e55-dirty","commitSource":"ldflags","builtAt":"2026-11-28T11:07:21Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T11-09-19-612Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-sessions | ok | 617 | - | - |  |
| 03-blocked | ok | 1069 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10358 /tmp/lcx-ui-probe/2026-11-28T11-09-19-612Z/artifacts/03-delivery-blocked.png | /tmp/lcx-ui-probe/2026-11-28T11-09-19-612Z/artifacts/03-delivery-blocked.web.png |  |
| 04-clean-checkout | ok | 416 | - | - |  |
| 05-ready | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10358 /tmp/lcx-ui-probe/2026-11-28T11-09-19-612Z/artifacts/05-delivery-ready.png | /tmp/lcx-ui-probe/2026-11-28T11-09-19-612Z/artifacts/05-delivery-ready.web.png |  |
| 06-confirm | ok | 305 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10358 /tmp/lcx-ui-probe/2026-11-28T11-09-19-612Z/artifacts/06-delivery-confirm.png | /tmp/lcx-ui-probe/2026-11-28T11-09-19-612Z/artifacts/06-delivery-confirm.web.png |  |
| 07-applied | ok | 407 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10358 /tmp/lcx-ui-probe/2026-11-28T11-09-19-612Z/artifacts/07-delivery-applied.png | /tmp/lcx-ui-probe/2026-11-28T11-09-19-612Z/artifacts/07-delivery-applied.web.png |  |
