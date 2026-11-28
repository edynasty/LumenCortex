# D4-2a（程序调试：Settings → Debugging 与 Run and Debug 视图）— 独立审核报告

> 审核者：`D42aReview`（没有参与 D4-2a 的实现）。
> 运行时报告的模型：`local-anthropic/combo/claude-opus-5-5`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-d4-2a`，分支 `review/desktop-2.0-d4-2a`，起始 `e30c4e7`。
> 修复提交 `7a22596`（`D42a-IR-F01`）、`46c9ef4`（`F02`）、`53b19f2`（`F03`）、`408a9f7`（`F04`）、`6fa94f1`（`F05`）、`bb94bb7`（`F06`）、`2409fab`（`F07`）、`06c9a3d`（`F08`）、`91d5841`（`F09`）、`09ab4cb`（`F10`，文档）与一个只加验证测试的提交 `bb5b856` 排在本报告之前；本报告与台账、ACCEPTANCE §2.4 一起提交。

## 1. 范围

被审核的区间是 `c7fd833..e30c4e7`（分支 `feat/desktop-2.0-harness-views`）：

- `fd92821` Go：`internal/backend/dap_debugger.go`（`hostDebugOptions`、`ProgramDebugHost`、`SetProgramDebugDiscovery`）、`runtime.go`（打开时记下 `debugSource`，`Close` 清掉）、`app_dap_debugger.go`、测试
- `71b919b` 前端：`components/ide/debug/*`（`DebugView`、`useProgramDebug`、`useDebugInspection`、`DebugSessionBar`、`DebugStack`、`DebugVariables`、`DebugGrant`、`DebugLaunch`、`debug-model`、`debug-copy`、`launch-memory`、`debug.css`）、`components/settings/DebugPane.tsx` 与注册 / 导航 / 搜索、`lib/debug-discovery.ts`、`lib/program-breakpoints.ts`、`lib/bridge.ts`、`lib/program-debug-types.ts`、`app/hooks/debug-conversation.ts`、IDE 侧栏与壳（`⇧⌘D`）、删除 `components/inspector/ProgramDebugPanel*` 及其词条、视觉夹具 `?debug=paused`、`visual-tests/run-debug.spec.ts`、Vitest
- `e30c4e7` 文档：IMPLEMENTATION D4-2a、ACCEPTANCE §2、截图 README 与四张图、`REVIEW_LEDGER` `M4-L04`–`L06`

设计契约：DESIGN §3.1–§3.8、§3.14、§3.15。D4-2b（§3.9–§3.11）与 D4-2c（§3.12–§3.13）未实现，不在范围内。

对照的 Core（只读）：`wt/core-req-02-host-file-read`（HEAD `6180347`）：`runtime/dap_debugger.go`（`DebugOptions`、`initDebug`、`SetDebugGrant` 撤销时 `CloseOwner`、`DebugEvaluate`）、`internal/debugger/manager.go`（`New` 的默认值、`Start` 的上限、事件里 `lost` → `stopSession` → 删除、`List` 按对话过滤、`Transfer`、`Inspect` 的 `count ≤ 100`）、`internal/debugger/control.go`（`ControlAndWait`、`Disconnect` 的清理值、`ErrStaleReference`）、`runtime/dap_view.go`。

没有修改：Core、实现者工作树 `wt/desktop-2.0-ide-editor`、其他工作树；`go.mod` 保持 `v0.1.4`（Go 命令经 `scripts/with-local-core.sh`，之后 `git diff --quiet go.mod go.sum` 成立）。没有推送、合并、打标签。临时 Playwright 配置与量宽度的临时用例跑完已删除；Playwright 重写的两张 1024 图已还原为提交里的版本。

**结论：PASSED WITH FIXES。** 没有 P0。四条 P1（`F02` 适配器崩溃的会话一闪而逝、`AC-D-10` 的"已断开"与原因无法出现；`F03` 切换宿主后旧宿主的启动 / 停止结果落进新宿主的视图；`F04` 切换宿主的那一次渲染把新检出的断点发给旧宿主的会话并改写其记录；`F05` 重新打开项目后仍显示旧引擎的授权与会话），四条 P2（`F01` 分离写成"程序已结束"；`F06` 变量第 100 个之后读不到；`F07` 程序继续后才回来的读取被当作当前；`F08` 用户操作遇到过期引用时不说明），两条 P3（`F09` 超过 4096 字符的参数行被记住后读回为空；`F10` 设计与注释把 Core 的会话上限写成每个对话）。全部已复现、修复、给出红 / 绿并各自提交。其余契约逐条核对通过（§2）。

## 2. 核对结果

| 契约 | 核对（证据） | 结论 |
|---|---|---|
| `DebugOptions.Discover` 与默认值 | Core `runtime/dap_debugger.go:23-31`：`Discover` 只在 `Open` 时探测预置；`internal/debugger/manager.go:162`、`:168` 默认 4 个会话、15 分钟。Desktop `hostDebugOptions`（`internal/backend/dap_debugger.go:122`）只给 `{Discover:true}`，其余交给 Core 默认 | 通过（"每个对话 4 个"的说法见 `F10`） |
| `LCX_DEBUG_CONFIG` 优先与错误 | `hostDebugOptions` 先看环境变量，存在就用 `debugOptions()` 并把错误原样返回给 `OpenWorkspace`（`runtime.go:129-131`），开关不参与；`TestDebugHostConfigurationRejectsAmbiguousInput` 等覆盖未知字段、拼接文档、超长、相对路径；设置页在 `environment` 时开关不可用（`DebugPane.tsx:68`） | 通过 |
| `debugSource` 一致性 | 只在新引擎与 supervisor 都建成之后、与 `engine` 同一把锁里写（`runtime.go:153`）；`hostDebugOptions` / `EvalOptions` / `lcx.Open` / `NewRunSupervisor` 任一失败都提前返回，旧引擎与旧来源一起保留；同一文件夹重开同样走这条路径；`Close` 清空（`:172`） | 通过 |
| 数据竞争 | `debugDiscover` / `debugSource` 的全部读写（`dap_debugger.go:136`、`:142`，`runtime.go:127`、`:153`、`:172`）都在 `r.mu` 下；`go test -race -count=1 ./internal/backend/` 通过。没有专门并发调用 `SetProgramDebugDiscovery` 与 `OpenWorkspace` 的测试，结论来自读代码 | 通过 |
| 每次打开前交开关 | `bridge.ts:354`、`:360` 在 `OpenWorkspace` / `PickWorkspace` 前调用 `SetProgramDebugDiscovery(debugDiscovery())`；本审核补 `lib/debug-discovery.test.ts`（`bb5b856`）钉住顺序（同一文件夹两次、选择文件夹）与"先改 Go 再改本机值"；视图与设置页经 `useProjectOpens` 在每次打开后重读配置 | 通过；会话部分见 `F05` |
| 重开提示 | `DebugPane.tsx:50-51`：只有项目已打开、非环境变量、且"打开时的来源是否为 setting"与当前开关不同时提示；`DebugView` 同理 | 通过 |
| 适配器列表 | `ProgramDebugHost` 不需会话，`debugAdapters(engine)` 带 Core 的不可用原因；`DebugView.test.tsx` 覆盖不可用不能启动 | 通过 |
| 宿主选择（§3.2） | `debug-model.ts:21-26`：工作树检出用其跟随的会话；项目检出只取 `runtimeKind === "local"` 的面板对话，别处运行的写原因；"新建调试对话"只由按钮触发（`App.tsx:313`） | 通过 |
| 宿主切换的代数保护 | `useProgramDebug` 的 `generation` 只护住了错误与重读：启动 / 停止的结果、切换那一次渲染里的旧状态都会泄漏 | `F03`、`F04` 已修 |
| 授权（§3.3，`AC-D-04`） | 没有授权时只有授权卡（§3.14 阶梯），没有启动入口；`DebugGrant.tsx:35` 只发勾选项；Core 撤销时 `CloseOwner`（`runtime/dap_debugger.go:88`），Desktop 改授权前确认、之后重读 | 通过 |
| 启动（§3.4） | `useProgramDebug.ts` `launch`：`Start` → 逐文件 `SetBreakpoints`（单文件失败记入验证结果，不中止）→ `configure` + `ControlAndWait` 2 s（`ADVANCE_WAIT`；Go 侧 `secondsToDuration` 上限 30 s，`app_runtime_events.go:30-38`）；保存断点变动时只对主人是你的活会话重发 | 通过（重发的宿主错配见 `F04`；异常过滤器 `O02`） |
| 启动记忆 | 每检出一条、≤64 条按 `usedAt` 淘汰、读时逐项校验类型与长度；参数行的读写上限不一致 | `F09` 已修；按调试器分别记住见 `O01` |
| 控制与主人（§3.5、§3.7） | `DebugSessionBar.tsx:46` 控制只在 `owner === "human"` 且会话活着且空闲时可用；Agent 控制时"接管"、你控制时"交还"，走 Core `Transfer`（`manager.go:783`，`epoch` 递增，之后重读）；推进 2 s、暂停 5 s | 通过 |
| 停止（§3.7） | 对话框三选（取消不调 Core）；Core `Disconnect`（`control.go:219-248`）无论是否 `terminateDebuggee` 都报 `disconnect`，Desktop 一律写"已结束" | `F01` 已修 |
| 断开（§3.8，`AC-D-10`） | Core 对适配器崩溃先置 `lost`、发 `debug.session.lost`，随即 `stopSession` 并从表里删除（`manager.go:603`、`:618`、`:1083`；Core 测试 `dap_contract_test.go:558`"crashed session still listed"）；Desktop 100 ms 后重读，会话直接消失 | `F02` 已修 |
| 调用栈与变量（§3.6） | 调用栈分页"加载更多栈帧"成立；变量只读第一页；继续运行时冻结只对新读取生效；用户操作遇过期引用时静默重读 | `F06`、`F07`、`F08` 已修 |
| `M4-L04` | 叶子行可聚焦、`title` 写全 `名: 类型 = 值`：Playwright 在 560 / 768 / 1024 × 浅 / 深里 `focus()`、`Shift+Tab` / `Tab` 回到它、`title` 断言为 `path: string = "/Users/demo/Projects/payments-api"` | 通过 |
| `M4-L06` | 同一临时用例：六种组合里 `.rd-frame-where`、`.rd-status-text`、`.rd-session-state` 都没有 `scrollWidth > clientWidth`，`.rd-body` 无横向溢出（560：258 px 宽；768：310；1024：194）。560 时侧栏以覆盖层出现，函数名以省略号截断而位置完整（截图已看） | 通过 |
| 旧面板删除 | `ProgramDebugPanel.tsx`、`.test.tsx`、`program-debug.css` 已删；旧面板用过的 39 个 `programDebug*` 词条在 `app-copy.ts` 里一个不剩；仍存的 `programDebugAdapter` / `Truncated` / `Kernel` 有别的使用者；`.pd-row` / `.pd-value` 被 `EditingPanel.tsx` 使用并已移到 `runtime-inspector.css`；全仓没有 `ProgramDebugPanel` 引用，入口只有 IDE 侧栏 | 通过 |
| 中英词条 | 101 个 `rd*` / `settingsDebug*` 键每个恰好出现两次（中 / 英），`AppCopy` 为两语联合类型，`tsc` 通过；本审核新增 `rdMoreVariables` 两语齐 | 通过 |
| 无障碍 | 变量 `role="tree"` / `treeitem`（`aria-expanded`、`aria-level`），状态行 `role="status" aria-live="polite"` 且状态为圆点 + 文字，控制条 `role="toolbar"` 带名，停止用 `Dialog`（标题、说明、取消），会话选择 `listbox`；`debug.css:138` 在减少动态时去掉过渡 | 通过（VoiceOver 未验证，§6） |
| 文档数字 | IMPLEMENTATION 的 145 文件 / 1105 项 = 本审核终点 149 / 1118 减去新增 4 个文件 13 项；Playwright 全量 232 与本审核同数；ACCEPTANCE 的 `AC-D-*` 状态没有夸大（打包均写"未进行"）。IMPLEMENTATION 说"调用栈 / 变量按需分页读取、`stale` 引用重读"在起点并不完全成立（`F06`、`F08`） | 已随修复成立 |

## 3. 发现

| ID | 严重度 | 触发 / 影响 | 复现（改前失败） | 根因 | 修复 | 红 / 绿 | 提交 |
|---|---|---|---|---|---|---|---|
| D42a-IR-F01 | P2 | 停止 → "分离"：程序继续运行，提示却写"已结束"。人会以为进程没了 | `DebugSessions.test.tsx`"reports a detach as a detach, not as a terminated program" | Core `Disconnect` 对终止与分离都报 `disconnect`（`control.go:248`）；`cleanupText` 只看清理值 | `cleanupText(cleanup, terminate, labels)`：`disconnect` 按所选写"已结束" / "已分离" | 红：找不到"Detached; the program keeps running."；绿：通过 | `7a22596` |
| D42a-IR-F02 | P1 | 外部结束 `lldb-dap`：会话从视图消失，不写"调试会话已断开"与原因——`AC-D-10` 无法达成，DESIGN §3.8 的"行留到 Core 不再列出"恰好等于不留 | "keeps a session whose adapter died, says it disconnected and why, after Core stops listing it" | Core 对 `lost` 随即 `stopSession` 并删除（`manager.go:603-618`、`:1083`）；视图只显示 `ProgramDebugState` 列出的会话 | `useProgramDebug` 收到 `debug.session.lost` 时保留该会话最后的快照为只读 `lost` 行（Core 的 `error`，否则事件的 `reason`），直到宿主变化 / 项目重开；不计入上限与改授权确认；DESIGN §3.8 改为实际做法 | 红：重读后会话消失，找不到状态行（`Unable to find role="status"`）；绿：状态"Disconnected"、警示"Debug session disconnected · adapter exited unexpectedly"、无控制条 | `46c9ef4` |
| D42a-IR-F03 | P1 | 启动或停止还在等 Core 时切到另一个宿主：旧宿主的会话被选中（新宿主自己的会话从视图消失），或旧宿主的"已结束 / 已分离"提示出现在新宿主下 | "does not let a launch answered after the host changed take over the new host's view"、"does not show a stop answered after the host changed under the new host" | `act` 的代数只护住错误与随后的重读；`setSelectedId` / `setNotice` 在 `await` 之后无条件执行 | `act` 给每个动作一个 `current()`；选择与提示都先检查它；Core 的结果仍写入按会话 ID 的记录 | 红（在 `F02` 之后的基线上重放）：2 failed；绿：通过 | `53b19f2` |
| D42a-IR-F04 | P1 | 从检出 A 的宿主切到检出 B 的宿主：那一次渲染里 `host`、`useBreakpoints(root)` 已是 B，状态仍是 A 的会话，重发效果把 B 的断点以 B 的宿主 ID 发给 A 的会话（Core 拒绝：会话不存在），并改写 A 会话的"已发送"记录；回到 A 时会重发并清掉 B 的路径 | "never sends the new checkout's breakpoints to the previous host's sessions"（红：`SetProgramDebugBreakpoints` 被以 `sessionId: "s2"` 调用，期望没有调用） | 状态不带它所属的宿主 | 状态与读它时的宿主（`F05` 后为"打开次数:宿主"）一起保存，不匹配时视为未读 | 红：1 failed；绿：通过 | `408a9f7` |
| D42a-IR-F05 | P1 | 设置页"重新打开"（或同一文件夹再次打开、或 `LCX_DEBUG_CONFIG` 宿主重开）：Core 换了引擎，授权与会话都没了，视图仍显示旧授权与"正在运行"的会话和可用的控制；点控制得到"会话不存在" | "reads the host's grant and sessions again after the project is opened again" | `useProgramDebug` 只在宿主 ID 变化时重读；Core 的授权与会话只在引擎内存里（`runtime/dap_debugger.go:57`） | `useProgramDebug({ opened })`：`useProjectOpens` 的计数与宿主一起构成作用域，每次打开都按新宿主处理 | 红：1 failed（找不到"Allow Debugging"，仍是旧的"Paused"会话）；绿：通过 | `6fa94f1` |
| D42a-IR-F06 | P2 | 一个有 150 个元素的数组只显示前 100 个，后面什么也不说 | "reads a scope's variables past the first 100 on request" | Core `Inspect` 每次至多 100（`manager.go:869`），分页的适配器回整页而不标 `truncated`；视图只读第一页 | 整页时末尾给"加载更多变量"，从已读数量处续读（`rdMoreVariables` 中英） | 红：找不到"Load More Variables"；绿：通过 | `bb94bb7` |
| D42a-IR-F07 | P2 | 停住时的读取（线程 → 栈 → 作用域 → 变量）还没回来就按了继续：读取回来后 `frozen:false`，上一停的帧与值显示为当前，没有"程序在运行"与变灰 | "does not present a read that answers after the program resumed as current" | 读取的序号只随新停住 / 换会话递增，不随离开可读状态递增 | 变为不可读时递增序号 | 红：`expected false to be true`（`frozen`）；绿：通过 | `2409fab` |
| D42a-IR-F08 | P2 | 选一帧 / 展开变量 / 打开线程时引用已过期：静默重读，选中的帧跳回栈顶，不写 DESIGN §3.6 的"程序已继续，请重新读取" | "says the program moved on when a picked frame's reference was stale" | 只有停住时的自动读取设置了 `retried` | 用户操作的过期分支与自动读取一样标记重读（`readStopAgain`） | 红：找不到提示；绿：通过 | `06c9a3d` |
| D42a-IR-F09 | P3 | 启动表单接受 16384 字符的参数行，记住时写入，读回时超过 4096 就当成空：下次表单与 F5 丢了参数 | `launch-memory.test.ts`"remembers an argument line as long as the form accepts" | 读取统一用 4096 上限 | `MAX_PROGRAM` / `MAX_ARGS` 由 `launch-memory` 导出，表单与读取同用 | 红：`args` 为空；绿：通过 | `91d5841` |
| D42a-IR-F10 | P3（文档） | DESIGN §3.1 与 `MAX_DEBUG_SESSIONS` 注释写"每个对话至多 4 个"；Core 对整个项目引擎计数（`manager.go:309`），`List` 只列宿主的（`:706-716`）。会话分散在几个对话时启动可用而被 Core 拒绝 | `grep` 两处原文与 Core 源码 | 设计时把 `MaxSessions` 读成按对话 | DESIGN §3.1、§3.4 与注释改为实际：宿主已有 4 个时提示；否则由 Core 以 `debug operation denied` 拒绝，Desktop 写"Core 拒绝了这个操作：不归你控制，或超出上限"（已有词条）。无行为变化 | 文档红即上述对照 | `09ab4cb` |

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 处置 / 建议 |
|---|---|---|---|
| D42a-IR-O01 | P3 | DESIGN §3.4 写"按检出与调试器记住上次的程序与参数"；实现（与 IMPLEMENTATION 的描述一致）每个检出只记一条，换调试器时程序与参数不随之切换 | 记录；是否按调试器分别记住属设计取舍，留给实现者在 D4-2b 前定 |
| D42a-IR-O02 | — | §3.4 的启动顺序含"发送保存的异常过滤器"；异常过滤器的保存与界面属 §3.9（D4-2b），本切片没有可发的过滤器 | 随 D4-2b |
| D42a-IR-O03 | — | `-race` 通过，但没有测试并发调用 `SetProgramDebugDiscovery` / `ProgramDebugHost` / `OpenWorkspace`；锁的正确性来自读代码 | 记录 |
| D42a-IR-O04 | — | `cleanup_failed` 的会话 Core 仍接受控制，Desktop 按 §3.8 不发；行留到 Core 不再列出 | 与设计一致，无需处理 |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型 | `cd frontend && npx tsc --noEmit -p .` | 通过（每个修复后与终点） |
| Vitest 全量（`F08` 之后） | `cd frontend && npx vitest run` | 147 文件 / 1114 项通过 |
| Vitest 全量（终点 `09ab4cb`） | 同上 | **149 文件 / 1118 项通过**（起点 145 / 1105 + 本审核新增 `DebugSessions.test.tsx` 6、`DebugInspection.test.tsx` 3、`launch-memory.test.ts` 2、`debug-discovery.test.ts` 2） |
| 每条发现的红 / 绿 | 新测试先在 `e30c4e7` 上全部失败（`DebugSessions` 6 / 6、`DebugInspection` 3 / 3、`launch-memory` 1 / 2）；`F03`–`F08` 另在前一修复之上 `git apply -R` 该修复重跑，只有本条失败 | 见 §3 |
| Go | `LCX_CORE_SOURCE=../core-req-02-host-file-read scripts/with-local-core.sh bash -c 'go build ./... && go vet ./... && go test -count=1 ./... && go test -race -count=1 ./internal/backend/'` | build / vet 通过；`ok …/LumenCortex-Desktop 16.7s`、`ok …/internal/backend 65.9s`；`-race`：`ok …/internal/backend 57.0s`；之后 `git diff --quiet go.mod go.sum` 成立 |
| Playwright 必跑 | 临时配置 `playwright.review-d42a.config.ts`（`baseURL http://127.0.0.1:34160`，`webServer: npx vite --host 127.0.0.1 --port 34160 --strictPort`，已删除）：`run-debug.spec.ts ide-agent-panel.spec.ts workspace-modes.spec.ts` | `F08` 之后与终点 `09ab4cb` 各 **28 passed** |
| Playwright 窄宽度 | 临时用例（已删除）：`?debug=paused`，560 / 768 / 1024 × 浅 / 深，量截断与溢出、叶子值的键盘焦点与提示 | 6 passed（§2 `M4-L04` / `L06` 两行） |
| Playwright 全量 | 同一临时配置 | `F08` 之后 **232 passed**（5.4 分钟）；终点 `09ab4cb` 重跑：必跑三份 **28 passed**，全量 **232 passed**（5.1 分钟） |

## 6. 局限（未能验证，需要打包验收或 Owner 确认）

- 一切真实调试行为：真实 `lldb-dap` 下的启动、断点验证、单步（`AC-D-06`）、Agent 启动的会话与接管（`AC-D-08`）、终止 / 分离对程序的实际效果（`AC-D-09`）、外部结束适配器后的"已断开"（`AC-D-10`，`F02` 只按 Core 源码与 Core 自己的测试建模，在 jsdom 里用事件验证）。本审核没有运行打包应用。
- Settings → Debugging 的"重新打开"在真实应用里换引擎后视图重读（`F05` 只在组件测试里验证）。
- VoiceOver 朗读状态行、树与对话框；真实键盘（只在 Chromium 里按 `Tab` / `Shift+Tab`）。
- 深浅两色观感只看了临时截图，没有更新提交里的图版（修复没有改变停住时的版式）。

## 7. 结论

**PASSED WITH FIXES。** `F02`–`F05`（P1）、`F01`、`F06`–`F08`（P2）、`F09`、`F10`（P3）已在 `review/desktop-2.0-d4-2a` 上修复并给出红 / 绿；观察 `O01`–`O04` 不阻塞。合并前请实现者按顺序拣选 `7a22596`、`46c9ef4`、`53b19f2`、`408a9f7`、`6fa94f1`、`bb94bb7`、`2409fab`、`06c9a3d`、`91d5841`、`bb5b856`、`09ab4cb` 与本报告提交；D4-2b 在同一批文件（`useProgramDebug.ts`、`DebugView.tsx`）上继续，拣选时注意 `useProgramDebug` 新增的 `opened` 参数与 `act(run(current))` 的签名。
