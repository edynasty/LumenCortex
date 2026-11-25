# UI probe report: m1-s0

- result: **fail**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"819409751e21f71d66c9b7f3cb8830aec7a1ff6b-dirty","commitSource":"ldflags","builtAt":"2026-11-25T12:46:15Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 101 | - | - |  |
| 02-home | ok | 102 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49302 /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/02-home-zh-dark-1440.png | /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/02-home-zh-dark-1440.web.png |  |
| 03-thread-a | ok | 314 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49302 /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/03-thread-a.png | /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/03-thread-a.web.png |  |
| 04-thread-b | ok | 305 | - | - |  |
| 05-refocus-a | ok | 102 | - | - |  |
| 06-close-active | ok | 306 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49302 /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/06-closed-a.png | /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/06-closed-a.web.png |  |
| 07-reopen | ok | 303 | - | - |  |
| 08-back-forward | ok | 410 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49302 /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/08-changes-view.png | /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/08-changes-view.web.png |  |
| 09-page-keys | ok | 724 | - | - |  |
| 10-menu-commands | ok | 977 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49302 /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/10-palette-open.png | /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/10-palette-open.web.png |  |
| 11-palette-close | ok | 236 | - | - |  |
| 12-pin-close-all | ok | 514 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49302 /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/12-pinned.png | /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/12-pinned.web.png |  |
| 13-unpin-restore | ok | 214 | - | - |  |
| 14-terminal-focus | ok | 509 | capture failed: Command failed: /usr/sbin/screencapture -x -o -l49302 /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/14-terminal-open.png | /tmp/lcx-ui-probe/2026-11-25T12-56-35-613Z/artifacts/14-terminal-open.web.png |  |
| 15-running-close-reopen | FAIL | 11289 | - | - | step returned pass: false |
