# UI probe report: m3-tether

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"8a259ffc354c0b4ff2c878efc84c65cd893440c4-dirty","commitSource":"ldflags","builtAt":"2026-11-28T01:00:01Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T01-01-13Z-m3-tether`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-sessions | ok | 203 | - | - |  |
| 03-open-a | ok | 205 | - | - |  |
| 04-follow | ok | 204 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8521 /tmp/lcx-ui-probe/2026-11-28T01-01-13Z-m3-tether/artifacts/04-tether-follow-1440.png | /tmp/lcx-ui-probe/2026-11-28T01-01-13Z-m3-tether/artifacts/04-tether-follow-1440.web.png |  |
| 05-terminal | ok | 100 | - | - |  |
| 06-marker | ok | 204 | - | - |  |
| 07-menu | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8521 /tmp/lcx-ui-probe/2026-11-28T01-01-13Z-m3-tether/artifacts/07-tether-menu-1440.png | /tmp/lcx-ui-probe/2026-11-28T01-01-13Z-m3-tether/artifacts/07-tether-menu-1440.web.png |  |
| 08-pinned | ok | 204 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8521 /tmp/lcx-ui-probe/2026-11-28T01-01-13Z-m3-tether/artifacts/08-tether-pinned-project-1440.png | /tmp/lcx-ui-probe/2026-11-28T01-01-13Z-m3-tether/artifacts/08-tether-pinned-project-1440.web.png |  |
| 09-pin-a | ok | 1221 | - | - |  |
| 10-after-restart | ok | 205 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l8529 /tmp/lcx-ui-probe/2026-11-28T01-01-13Z-m3-tether/artifacts/10-tether-after-restart-1440.png | /tmp/lcx-ui-probe/2026-11-28T01-01-13Z-m3-tether/artifacts/10-tether-after-restart-1440.web.png |  |
