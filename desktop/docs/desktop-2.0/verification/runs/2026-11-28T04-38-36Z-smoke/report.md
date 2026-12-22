# UI probe report: smoke

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:35:51Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-38-36-708Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-ready | ok | 103 | - | - |  |
| 02-open-project | ok | 103 | - | - |  |
| 03-project-open | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9213 /tmp/lcx-ui-probe/2026-11-28T04-38-36-708Z/artifacts/03-project-open.png | /tmp/lcx-ui-probe/2026-11-28T04-38-36-708Z/artifacts/03-project-open.web.png |  |
| 04-isolation | ok | 102 | - | - |  |
| 05-main-pane | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9213 /tmp/lcx-ui-probe/2026-11-28T04-38-36-708Z/artifacts/05-new-thread.png | /tmp/lcx-ui-probe/2026-11-28T04-38-36-708Z/artifacts/05-new-thread.web.png |  |
