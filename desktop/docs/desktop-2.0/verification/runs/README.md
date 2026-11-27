# 打包应用探针的运行记录

探针（[../UI_PROBE.md](../UI_PROBE.md)）把每次运行写在 `/tmp/lcx-ui-probe/<时间戳>/`，那里会被清理。验收记录引用的运行复制到这里，成为可追溯的项目资产。

| 文件 | 内容 |
|---|---|
| `report.md`、`report.json` | 运行器写出的原样报告：探针包的版本（提交、构建时间、Core 版本）、macOS 版本、每一步的结果与返回值、真实输入的请求与结果、重启记录 |
| `*.png` | 步骤要求截图时 WKWebView 自己的渲染（`ProbeSnapshot`，`takeSnapshot`），从 2 倍缩到 1 倍以控制体积。只有网页内容，没有 AppKit 的交通灯。窗口截图（`screencapture`）在这些运行里都失败了：执行进程当时没有屏幕录制权限（2026-11-25 检查 `CGPreflightScreenCaptureAccess` 为假），报告里记有失败的命令 |

报告里的路径（`/tmp/lcx-ui-probe/…`）是运行时的路径；运行目录里的隔离主目录与夹具项目在运行结束时已删除。报告不含密钥：探针的模型是本地假模型，密钥是环境变量引用，值不进报告。

| 运行 | 场景 | 探针包 | 结果 | 引用处 |
|---|---|---|---|---|
| `2026-11-25T12-47-19Z-m3-panel` | Agent 面板（14 步） | `8194097-dirty`，12:46Z（代码即 `2cce87c`） | 14 / 14；终端快照暴露 `M3-L02` | [module-3-ide/ACCEPTANCE.md](../../module-3-ide/ACCEPTANCE.md) |
| `2026-11-25T12-55-28Z-m1-s3` | IDE 外壳（13 步） | 同上 | 13 / 13 | 同上 §3；[module-1-shell/ACCEPTANCE.md](../../module-1-shell/ACCEPTANCE.md) §3.3 |
| `2026-11-25T12-56-06Z-m1-r3` | 标题行（16 步） | 同上 | 16 / 16 | 同上 |
| `2026-11-25T12-56-35Z-m1-s0` | Tab、导航等（26 步） | 同上 | 第 15 步失败（`M3-L03`） | module-3 ACCEPTANCE §3 |
| `2026-11-25T12-57-11Z-m1-s2` | 设置（8 步） | 同上 | 8 / 8 | 同上 |
| `2026-11-25T12-58-26Z-m1-s0`、`…T12-59-09Z-m1-s0` | 同上，断言未改的重跑 | 同上 | 26 / 26 | 同上 |
| `2026-11-25T13-00-46Z-m1-s0` | 同上，`M3-L03` 修正后 | 同上 | 26 / 26 | 同上 |
| `2026-11-25T13-07-13Z-m3-panel` | Agent 面板，`M3-L02` 修复后 | 同上 | 14 / 14 | module-3 ACCEPTANCE §2、§4 |
| `2026-11-25T13-29-57Z-m1-s3` | IDE 外壳（13 步），朗读区记录 | `9c6fd5d`，13:29Z | 13 / 13；真实 `⌃⌘2` / `⌃⌘1` 后朗读区为"IDE 视图""Agents 视图" | [module-1-shell/ACCEPTANCE.md](../../module-1-shell/ACCEPTANCE.md) §3.3（AC-S-01） |
| `2026-11-26T08-06-01Z-m1-s2r` | 设置重构（18 步） | `f8a3bbb-dirty`，08:05Z | 失败：渲染检查未过，一步未执行。窗口停放在另一应用的全屏 Space 所在的显示器上，不被渲染；`48eec47` 修复。不是应用的缺陷 | [module-1-shell/ACCEPTANCE.md](../../module-1-shell/ACCEPTANCE.md) §3 |
| `2026-11-26T08-23-34Z-smoke` | 冒烟（5 步） | `48eec47`，08:22Z | 5 / 5 | 同上（S2-R 之后的回归） |
| `2026-11-26T08-23-40Z-m1-s0` | Tab、导航等（26 步） | 同上 | 26 / 26 | 同上 |
| `2026-11-26T08-24-13Z-m1-s2` | 设置（8 步） | 同上 | 8 / 8 | 同上 |
| `2026-11-26T08-24-21Z-m1-r3` | 标题行（16 步） | 同上 | 16 / 16 | 同上 |
| `2026-11-26T08-24-44Z-m1-s3` | IDE 外壳（13 步） | 同上 | 13 / 13 | 同上 |
| `2026-11-26T08-25-10Z-m3-panel` | Agent 面板（14 步） | 同上 | 14 / 14 | 同上 |
| `2026-11-26T08-30-53Z-m1-s2r` | 设置重构（18 步），场景即 `5f5bc78` | 同上 | 18 / 18；8 张快照 | [module-1-shell/ACCEPTANCE.md](../../module-1-shell/ACCEPTANCE.md) §3.5 |
| `2026-11-27T01-51-10Z-smoke` | 冒烟（5 步） | `c88501f`，01:50Z（未提交的只有文档与 `design-lab/screens.lab.ts`） | 5 / 5；首页快照（提问 `--text-xl`） | [module-1-shell/ACCEPTANCE.md](../../module-1-shell/ACCEPTANCE.md) §3.5 |
| `2026-11-27T01-51-20Z-m1-s2r` | 设置重构（22 步：加入模型面板的草稿 19–22） | 同上 | 22 / 22；快照 `21-model-reopened`（恢复的 Provider 表单、"OpenAI Compatible"） | 同上 |
| `2026-11-27T03-15-25Z-m1-s4` | S4（14 步）：命令面板、转到文件、`F6`、重置布局、All Tabs、关闭锁宽 | `18d1072`，03:12Z（工作树干净，报告里 `commit` 不带 `-dirty`） | 14 / 14；7 张快照 | [module-1-shell/ACCEPTANCE.md](../../module-1-shell/ACCEPTANCE.md) §3.6 |
| `2026-11-27T03-13-06Z-smoke`、`…03-13-14Z-m1-s0`、`…03-13-48Z-m1-s2`、`…03-13-56Z-m1-s2r`、`…03-14-12Z-m1-r3`、`…03-14-34Z-m1-s3`、`…03-15-00Z-m3-panel` | 其余 7 个场景，S4 之后的回归（只存报告，快照与先前的运行相同用途，不重复存） | 同上 | 5 / 5、26 / 26、8 / 8、22 / 22、16 / 16、13 / 13、14 / 14 | 同上 |
| `2026-11-27T03-17-59Z-blur-check` | 对照实验：`m1-s4` 步骤 01–05，再加一步关掉面板的 `backdrop-filter`（`06-no-blur.js`，一次性场景，不在 `scenarios/` 里） | 同上 | 6 / 6；`05-blur-on.png` 与 `06-blur-off.png` 逐字节相同：快照不画毛玻璃 | [../UI_PROBE.md](../UI_PROBE.md) §4 |
| `2026-11-27T03-27-12Z-m1-s2r` | 设置重构（24 步：加入 `S2R-IR-F02` 的编辑态 API Key 区块 23 与 `S2R-IR-F03` 的整页搜索结果 24） | 同上 | 24 / 24；快照 `23-provider-edit`、`24-pane-result` | [module-1-shell/ACCEPTANCE.md](../../module-1-shell/ACCEPTANCE.md) §3.5、[REVIEW_LEDGER.md](../../REVIEW_LEDGER.md) S2-R |
| `2026-11-27T04-12-56Z-m1-s5` | S5（`m1-s5`）在修复 `InspectorFrame` 之前的探针包上：红 | `8ca750d-dirty`，03:52Z（S5 进行中的工作树，`InspectorFrame` 未改） | 步骤 03 失败：模式切换后一帧，后面的工作区里在跑 `inspectorEnter @ sheet inspector`、`fade-in @ tp-pane`、`fade-in @ tab is-active` | [module-1-shell/IMPLEMENTATION.md](../../module-1-shell/IMPLEMENTATION.md) §10 |
| `2026-11-27T04-19-10Z-m1-s5`、`…04-19-51Z-m1-s5` | 同上，修复后：绿（两次） | `758c403-dirty`，04:18Z，代码与 `be2a847` 相同（尚未提交） | 5 / 5、5 / 5；`budget`：IDE 侧栏开合（终端打开）两次都超出；第一次另有侧栏视图切换 22 ms | 同上 |
| `2026-11-27T04-22-58Z-sidebar-terminal-ab` | 诊断：IDE 侧栏开合 10 次终端关闭、10 次终端打开（`03-sidebar-terminal-ab.js`，一次性场景，与报告一起存放，不在 `scenarios/` 里；步骤 01–02 同 `m1-s5`） | 同上 | 3 / 3；终端关闭：112 个运动中间隔，没有超过 20 ms 的；终端打开：110 个中 8 个（21–29 ms，都在约第 55 ms） | [../../LC_DESKTOP_MOTION_SPEC.md](../../LC_DESKTOP_MOTION_SPEC.md) §6 |
| `2026-11-27T04-28-33Z-m1-s5` | S5 验收运行 | `be2a847-dirty`，04:26Z：未提交的只有三份文档与构建自己删除的 `frontend/dist/.keep`，应用代码即 `be2a847` | 5 / 5；`budget` 见 [module-1-shell/ACCEPTANCE.md](../../module-1-shell/ACCEPTANCE.md) §3.7 | 同上 |
| `2026-11-27T04-26-24Z-m1-r3`、`…04-26-47Z-m1-s0`、`…04-27-22Z-m1-s2`、`…04-27-30Z-m1-s2r`、`…04-27-47Z-m1-s3`、`…04-28-13Z-m1-s4`、`…04-29-13Z-m3-panel`、`…04-29-37Z-smoke` | 其余 8 个场景，S5 之后的回归（只存报告） | 同上 | 16 / 16、26 / 26、8 / 8、24 / 24、13 / 13、14 / 14、14 / 14、5 / 5 | 同上 |
| `2026-11-27T04-57-18Z-m1-s4` | S4 独立审核之后：审核要求的步骤（`S4-IR-F01` 15–18、`F02` 19–20）与 `S4-IR-O03` 的 `F6`（21–22） | `f1b8fd5`，04:56Z；构建时未提交的只有步骤 15–22 本身（不进应用），随后提交为 `36f8c35` | 22 / 22；9 张快照 | [module-1-shell/ACCEPTANCE.md](../../module-1-shell/ACCEPTANCE.md) §3.6 |
| `2026-11-27T04-59-26Z-m1-r3`、`…04-59-53Z-m1-s0`、`…05-00-27Z-m1-s2`、`…05-00-36Z-m1-s2r`、`…05-00-57Z-m1-s3`、`…05-01-23Z-m1-s5`、`…05-02-02Z-m3-panel`、`…05-02-30Z-smoke` | 其余 8 个场景，`useLightDismiss`（所有弹出层）之后的回归（只存报告） | 同上 | 16 / 16、26 / 26、8 / 8、24 / 24、13 / 13、5 / 5、14 / 14、5 / 5 | 同上 |
| `2026-11-27T05-12-21Z-m1-s5-red` | `S5-IR-O01` 的红：`m1-s5/03` 改为等消息画出再采样，在撤掉 `a2ed26c`（切回不重播）的探针包上运行 | `c535260-dirty`，05:11Z：未提交的只有对 `a2ed26c` 的撤销（临时工作树，运行后删除） | 2 / 3，步骤 03 失败：三次 `tabSwitch` 都有 `rise-in` | [../../REVIEW_LEDGER.md](../../REVIEW_LEDGER.md) 模块 1 · S5 |
| `2026-11-27T05-12-56Z-m1-s5` | `S5-IR-O01` 的绿：同一场景在修复后的探针包上 | `f1b8fd5`（04:56Z；之后到本次运行只改了测试与文档） | 5 / 5；`budget` 为空 | 同上 |
