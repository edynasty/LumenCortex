# UI probe report: m1-s0

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-ide-editor/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"32c2fc65359f01958d2995dd77ac5bdb84236e55-dirty","commitSource":"ldflags","builtAt":"2026-11-28T11:07:21Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 122 | - | - |  |
| 02-home | ok | 205 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10366 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/02-home-zh-dark-1440.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/02-home-zh-dark-1440.web.png |  |
| 03-thread-a | ok | 514 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10366 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/03-thread-a.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/03-thread-a.web.png |  |
| 04-thread-b | ok | 410 | - | - |  |
| 05-refocus-a | ok | 191 | - | - |  |
| 06-close-active | ok | 215 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10366 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/06-closed-a.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/06-closed-a.web.png |  |
| 07-reopen | ok | 302 | - | - |  |
| 08-back-forward | ok | 417 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10366 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/08-changes-view.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/08-changes-view.web.png |  |
| 09-page-keys | ok | 719 | - | - |  |
| 10-menu-commands | ok | 1021 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10366 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/10-palette-open.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/10-palette-open.web.png |  |
| 11-palette-close | ok | 203 | - | - |  |
| 12-pin-close-all | ok | 514 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10366 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/12-pinned.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/12-pinned.web.png |  |
| 13-unpin-restore | ok | 203 | - | - |  |
| 14-terminal-focus | ok | 508 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10366 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/14-terminal-open.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/14-terminal-open.web.png |  |
| 15-running-close-reopen | ok | 10677 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10366 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/15-reopened-after-run.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/15-reopened-after-run.web.png |  |
| 16-project-switch | ok | 1315 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10366 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/16-project-switch-confirm.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/16-project-switch-confirm.web.png |  |
| 17-project-switch-cancel-confirm | ok | 613 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10366 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/17-second-project.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/17-second-project.web.png |  |
| 18-back-to-first-project | ok | 408 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10366 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/18-first-project-restored.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/18-first-project-restored.web.png |  |
| 19-before-restart | ok | 1017 | - | - |  |
| 20-after-restart | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10372 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/20-after-restart.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/20-after-restart.web.png |  |
| 21-width-1180 | ok | 204 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10372 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/21-zh-dark-1180.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/21-zh-dark-1180.web.png |  |
| 22-width-820 | ok | 419 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10372 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/22-zh-dark-820.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/22-zh-dark-820.web.png |  |
| 23-width-560 | ok | 104 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10372 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/23-zh-dark-560.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/23-zh-dark-560.web.png |  |
| 24-light-theme | ok | 102 | - | - |  |
| 25-light-1440 | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l10372 /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/25-zh-light-1440.png | /tmp/lcx-ui-probe/2026-11-28T11-09-39-939Z/artifacts/25-zh-light-1440.web.png |  |
| 26-cmd-w-last | ok | 1115 | - | - |  |
