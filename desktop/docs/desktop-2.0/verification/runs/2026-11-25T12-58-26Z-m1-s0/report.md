# UI probe report: m1-s0

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"819409751e21f71d66c9b7f3cb8830aec7a1ff6b-dirty","commitSource":"ldflags","builtAt":"2026-11-25T12:46:15Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-home | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49309 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/02-home-zh-dark-1440.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/02-home-zh-dark-1440.web.png |  |
| 03-thread-a | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49309 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/03-thread-a.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/03-thread-a.web.png |  |
| 04-thread-b | ok | 303 | - | - |  |
| 05-refocus-a | ok | 202 | - | - |  |
| 06-close-active | ok | 304 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49309 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/06-closed-a.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/06-closed-a.web.png |  |
| 07-reopen | ok | 303 | - | - |  |
| 08-back-forward | ok | 406 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49309 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/08-changes-view.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/08-changes-view.web.png |  |
| 09-page-keys | ok | 706 | - | - |  |
| 10-menu-commands | ok | 936 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49309 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/10-palette-open.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/10-palette-open.web.png |  |
| 11-palette-close | ok | 211 | - | - |  |
| 12-pin-close-all | ok | 504 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49309 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/12-pinned.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/12-pinned.web.png |  |
| 13-unpin-restore | ok | 203 | - | - |  |
| 14-terminal-focus | ok | 506 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49309 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/14-terminal-open.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/14-terminal-open.web.png |  |
| 15-running-close-reopen | ok | 10378 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49309 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/15-reopened-after-run.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/15-reopened-after-run.web.png |  |
| 16-project-switch | ok | 1329 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49309 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/16-project-switch-confirm.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/16-project-switch-confirm.web.png |  |
| 17-project-switch-cancel-confirm | ok | 511 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49309 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/17-second-project.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/17-second-project.web.png |  |
| 18-back-to-first-project | ok | 508 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49309 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/18-first-project-restored.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/18-first-project-restored.web.png |  |
| 19-before-restart | ok | 1026 | - | - |  |
| 20-after-restart | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49311 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/20-after-restart.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/20-after-restart.web.png |  |
| 21-width-1180 | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49311 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/21-zh-dark-1180.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/21-zh-dark-1180.web.png |  |
| 22-width-820 | ok | 403 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49311 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/22-zh-dark-820.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/22-zh-dark-820.web.png |  |
| 23-width-560 | ok | 202 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49311 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/23-zh-dark-560.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/23-zh-dark-560.web.png |  |
| 24-light-theme | ok | 202 | - | - |  |
| 25-light-1440 | ok | 101 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49311 /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/25-zh-light-1440.png | /tmp/lcx-ui-probe/2026-11-25T12-58-26-494Z/artifacts/25-zh-light-1440.web.png |  |
| 26-cmd-w-last | ok | 1015 | - | - |  |
