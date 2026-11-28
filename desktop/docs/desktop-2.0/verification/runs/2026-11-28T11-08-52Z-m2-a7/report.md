# UI probe report: m2-a7

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"32c2fc65359f01958d2995dd77ac5bdb84236e55-dirty","commitSource":"ldflags","builtAt":"2026-11-28T11:07:21Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T11-08-52-767Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 105 | - | - |  |
| 02-tool-run | ok | 507 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10351 /tmp/lcx-ui-probe/2026-11-28T11-08-52-767Z/artifacts/02-timeline-run.png | /tmp/lcx-ui-probe/2026-11-28T11-08-52-767Z/artifacts/02-timeline-run.web.png |  |
| 03-tool-detail | ok | 205 | - | - |  |
| 04-tool-detail | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10351 /tmp/lcx-ui-probe/2026-11-28T11-08-52-767Z/artifacts/04-timeline-detail.png | /tmp/lcx-ui-probe/2026-11-28T11-08-52-767Z/artifacts/04-timeline-detail.web.png |  |
| 05-pause | ok | 14019 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10351 /tmp/lcx-ui-probe/2026-11-28T11-08-52-767Z/artifacts/05-timeline-paused.png | /tmp/lcx-ui-probe/2026-11-28T11-08-52-767Z/artifacts/05-timeline-paused.web.png |  |
| 06-resume | ok | 510 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10351 /tmp/lcx-ui-probe/2026-11-28T11-08-52-767Z/artifacts/06-timeline-resumed.png | /tmp/lcx-ui-probe/2026-11-28T11-08-52-767Z/artifacts/06-timeline-resumed.web.png |  |
