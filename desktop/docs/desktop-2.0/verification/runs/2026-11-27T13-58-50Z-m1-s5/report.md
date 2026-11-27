# UI probe report: m1-s5

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"4482b498a6695a6286452ef8c4f0798ffe74ce61-dirty","commitSource":"ldflags","builtAt":"2026-11-27T13:55:32Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T13-58-50-431Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 102 | - | - |  |
| 02-threads | ok | 606 | - | - |  |
| 03-agents-motion | ok | 17650 | - | - |  |
| 04-ide-terminal-motion | ok | 13826 | - | - |  |
| 05-drawer-768 | ok | 4038 | - | - |  |
