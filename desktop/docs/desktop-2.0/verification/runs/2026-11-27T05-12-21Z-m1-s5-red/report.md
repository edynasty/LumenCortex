# UI probe report: m1-s5

- result: **fail**
- bundle: `/tmp/s5o01-red/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"c535260d19cf6c25ca6b1c3b3b538a7f01c43d00-dirty","commitSource":"ldflags","builtAt":"2026-11-27T05:11:45Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"v0.1.4","coreLocal":false,"coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-11-27T05-12-21-177Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 103 | - | - |  |
| 02-threads | ok | 509 | - | - |  |
| 03-agents-motion | FAIL | 17656 | - | - | step returned pass: false |
