# UI probe report: dt07-thread

- result: **pass**
- bundle: `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-dt-implementation/build/probe/LumenCortex Desktop Probe.app`
- bundle version: `{"app":"LumenCortex Desktop","appVersion":"0.1.0","commit":"b9c4eb1f54989d1783eac1f1f419a1cbcb7ef554-dirty","commitSource":"ldflags","builtAt":"2026-12-02T04:05:47Z","coreModule":"github.com/edynasty/LumenCortex","coreVersion":"(devel)","coreLocal":true,"coreLocalPath":"/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-req-02-host-file-read","coreRuntimeVersion":"0.1.4-preview","goVersion":"go1.26.5","goos":"darwin","goarch":"arm64","probe":true}`
- macOS: 27.0.1
- rendering gate: ok (visibility visible, raf true)
- document.hasFocus(): false (the app is not the active app; focus-gated rendering may differ)
- run directory: `/tmp/lcx-ui-probe/2026-12-02T04-06-45-533Z`

| step | result | ms | window capture | web snapshot | error |
|---|---|---|---|---|---|
| 01-open-project | ok | 209 | - | - |  |
| 02-delivery-tail | ok | 3152 | /tmp/lcx-ui-probe/2026-12-02T04-06-45-533Z/artifacts/02-delivery-tail.png | /tmp/lcx-ui-probe/2026-12-02T04-06-45-533Z/artifacts/02-delivery-tail.web.png |  |
| 03-changes-line-review | ok | 605 | /tmp/lcx-ui-probe/2026-12-02T04-06-45-533Z/artifacts/03-changes-line-review.png | /tmp/lcx-ui-probe/2026-12-02T04-06-45-533Z/artifacts/03-changes-line-review.web.png |  |
| 04-open-in-ide-stage-all | ok | 1018 | /tmp/lcx-ui-probe/2026-12-02T04-06-45-533Z/artifacts/04-ide-scm-stage-all.png | /tmp/lcx-ui-probe/2026-12-02T04-06-45-533Z/artifacts/04-ide-scm-stage-all.web.png |  |
