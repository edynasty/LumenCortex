# UI probe report: m2-a6

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"6f6a0f05890f2ee2a74acea6376d4d450eedfb0d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T03:03:35Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-a7-reg/2026-11-28T03-14-46Z-m2-a6`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-gate-header | ok | 407 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9050 /tmp/lcx-a7-reg/2026-11-28T03-14-46Z-m2-a6/artifacts/02-gate-header.png | /tmp/lcx-a7-reg/2026-11-28T03-14-46Z-m2-a6/artifacts/02-gate-header.web.png |  |
| 03-english | ok | 104 | - | - |  |
| 04-inspector-320 | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9050 /tmp/lcx-a7-reg/2026-11-28T03-14-46Z-m2-a6/artifacts/04-inspector-320.png | /tmp/lcx-a7-reg/2026-11-28T03-14-46Z-m2-a6/artifacts/04-inspector-320.web.png |  |
| 05-inspector-280 | ok | 405 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9050 /tmp/lcx-a7-reg/2026-11-28T03-14-46Z-m2-a6/artifacts/05-inspector-280.png | /tmp/lcx-a7-reg/2026-11-28T03-14-46Z-m2-a6/artifacts/05-inspector-280.web.png |  |
