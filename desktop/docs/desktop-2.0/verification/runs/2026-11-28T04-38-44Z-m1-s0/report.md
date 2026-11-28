# UI probe report: m1-s0

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"314e1f0f34e84d5e4e5f85346198c1ef00be056d-dirty","commitSource":"ldflags","builtAt":"2026-11-28T04:35:51Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-home | ok | 104 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9215 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/02-home-zh-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/02-home-zh-dark-1440.web.png |  |
| 03-thread-a | ok | 509 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9215 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/03-thread-a.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/03-thread-a.web.png |  |
| 04-thread-b | ok | 405 | - | - |  |
| 05-refocus-a | ok | 202 | - | - |  |
| 06-close-active | ok | 310 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9215 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/06-closed-a.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/06-closed-a.web.png |  |
| 07-reopen | ok | 306 | - | - |  |
| 08-back-forward | ok | 409 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9215 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/08-changes-view.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/08-changes-view.web.png |  |
| 09-page-keys | ok | 812 | - | - |  |
| 10-menu-commands | ok | 910 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9215 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/10-palette-open.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/10-palette-open.web.png |  |
| 11-palette-close | ok | 203 | - | - |  |
| 12-pin-close-all | ok | 508 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9215 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/12-pinned.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/12-pinned.web.png |  |
| 13-unpin-restore | ok | 201 | - | - |  |
| 14-terminal-focus | ok | 506 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9215 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/14-terminal-open.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/14-terminal-open.web.png |  |
| 15-running-close-reopen | ok | 10558 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9215 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/15-reopened-after-run.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/15-reopened-after-run.web.png |  |
| 16-project-switch | ok | 1321 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9215 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/16-project-switch-confirm.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/16-project-switch-confirm.web.png |  |
| 17-project-switch-cancel-confirm | ok | 613 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9215 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/17-second-project.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/17-second-project.web.png |  |
| 18-back-to-first-project | ok | 507 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9215 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/18-first-project-restored.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/18-first-project-restored.web.png |  |
| 19-before-restart | ok | 911 | - | - |  |
| 20-after-restart | ok | 203 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9217 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/20-after-restart.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/20-after-restart.web.png |  |
| 21-width-1180 | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9217 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/21-zh-dark-1180.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/21-zh-dark-1180.web.png |  |
| 22-width-820 | ok | 405 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9217 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/22-zh-dark-820.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/22-zh-dark-820.web.png |  |
| 23-width-560 | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9217 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/23-zh-dark-560.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/23-zh-dark-560.web.png |  |
| 24-light-theme | ok | 102 | - | - |  |
| 25-light-1440 | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l9217 /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/25-zh-light-1440.png | /tmp/lcx-ui-probe/2026-11-28T04-38-44-973Z/artifacts/25-zh-light-1440.web.png |  |
| 26-cmd-w-last | ok | 1119 | - | - |  |
