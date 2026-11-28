# UI probe report: m2-a5

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-14-30Z-m2-a5`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-sessions | ok | 507 | - | - |  |
| 03-blocked | ok | 617 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9043 /tmp/lcx-a7-reg/2026-11-28T03-14-30Z-m2-a5/artifacts/03-delivery-blocked.png | /tmp/lcx-a7-reg/2026-11-28T03-14-30Z-m2-a5/artifacts/03-delivery-blocked.web.png |  |
| 04-clean-checkout | ok | 308 | - | - |  |
| 05-ready | ok | 103 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9043 /tmp/lcx-a7-reg/2026-11-28T03-14-30Z-m2-a5/artifacts/05-delivery-ready.png | /tmp/lcx-a7-reg/2026-11-28T03-14-30Z-m2-a5/artifacts/05-delivery-ready.web.png |  |
| 06-confirm | ok | 309 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9043 /tmp/lcx-a7-reg/2026-11-28T03-14-30Z-m2-a5/artifacts/06-delivery-confirm.png | /tmp/lcx-a7-reg/2026-11-28T03-14-30Z-m2-a5/artifacts/06-delivery-confirm.web.png |  |
| 07-applied | ok | 409 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9043 /tmp/lcx-a7-reg/2026-11-28T03-14-30Z-m2-a5/artifacts/07-delivery-applied.png | /tmp/lcx-a7-reg/2026-11-28T03-14-30Z-m2-a5/artifacts/07-delivery-applied.web.png |  |
