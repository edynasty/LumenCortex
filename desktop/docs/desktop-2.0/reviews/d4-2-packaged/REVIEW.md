# D4-2 打包验收的修复与探针 m4-d2 — 独立审核报告

> 审核者：`D42PReview`（没有参与 D4-2 的实现与打包验收）。
> 运行时报告的模型：`local-anthropic/combo/claude-opus-5-5`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-d4-2-packaged`，分支 `review/desktop-2.0-d4-2-packaged`，起始 `378d5ea`。
> 修复提交 `f87cb7a`（`D42P-IR-F01`）、`f266c2f`（`F02`）、`cede43c`（`F03`）排在本报告之前；本报告与台账、ACCEPTANCE §5.6、路线图一起提交。

## 1. 范围

区间 `5767d03..378d5ea`（分支 `feat/desktop-2.0-harness-views`），只看这些提交：

- `4deff80` fix(debug) `M4-L12`–`L15`：`useProgramDebug.ts`、`useIdeDebug.ts`、`useDebugConsole.ts`、`DebugConsole.tsx`、`DebugGrant.tsx`、`debug-copy.ts`、`app-copy.ts` 与三份测试。
- `d1d572d` fix(debug) `M4-L16`：`DebugSessionBar.tsx`、测试、探针步骤 04 / 17。
- `285f873` test(probe)：`run.mjs`（`host` 动作 `find` / `alive` / `kill` / `release`、自有进程的收尾）、`fake-model.mjs`（`[call]` / `[hold]`）、`native-input.swift`、`README.md`、`scenarios/m4-d2/*`。
- `cf7eb38` 图版；`ce305c1`、`378d5ea` 文档：module-4-debug `DESIGN` / `IMPLEMENTATION` / `ACCEPTANCE`（§5 为新增）、`ACCEPTANCE_MATRIX.md`、`REVIEW_LEDGER.md`、`IMPLEMENTATION_ROADMAP.md`、`verification/runs/README.md` 与运行目录 `verification/runs/2026-11-28T09-04-36Z-m4-d2/`。

对照的 Core（只读）：`wt/core-req-02-host-file-read`（`6180347`）`runtime/dap_debugger.go`（`SetDebugGrant`：收窄 `AllowEvaluate` / `AllowAttach` 或关闭即 `CloseOwner`；`startProgramDebug` 把当时的 `AllowEvaluate` / `AllowAttach` 写进会话；`programEvaluate` 先看对话当前授权）、`runtime/dap_tools.go`（`debugTools`：`PolicyFull` 且受信任且已授权，在运行开始时绑定；`runDebugger.control`：`RunID` 不符即"debug session belongs to another run"）、`internal/debugger/manager.go`（`Evaluate` 看 `s.opts.AllowEvaluate`；事件循环只在 `continued` 上改 `running`；`Transfer` 只改主人与 `epoch`，不动 `RunID`；`CloseRun` 按 `RunID` 关闭，含已接管的）、`internal/debugger/control.go`（`Disconnect` 的 `disconnect` / `detach`（仅 MCP 适配器）/ `kill`，已关闭的会话也回 `kill`；`ControlAndWait` 不按状态拦截 `pause`）、`internal/debugger/attach.go`（附加看 `s.opts.AllowAttach`）。Desktop 适配层 `internal/backend/dap_debugger.go` `ProgramDebugState`（先读授权、再列会话，非原子）。

没有修改：Core、实现者工作树 `wt/desktop-2.0-ide-editor`、其他工作树。没有推送、合并、打标签。`frontend/node_modules` 是指向 `wt/desktop-2.0-review-d4-2c/frontend/node_modules` 的符号链接（两边 `package-lock.json` 逐字节相同），未提交；锁文件未动。本审核自己的 Vite（`127.0.0.1:34197`）与临时配置 `/tmp/pw-d42p.config.ts` 用完即停 / 弃；Playwright 图版用例改写了 9 张 `module-4-debug/screenshots/*.png`（渲染噪声），已 `git checkout` 还原，不在任何提交里。临时复现脚本 `/tmp/d42p-hold.mjs`、`/tmp/d42p-hold2.mjs`、`/tmp/d42p-layers.swift` 不进仓库。

**结论：PASSED WITH FIXES。** 一条 P2 产品缺陷、一条 P3 探针缺陷、一条 P3 验收证据失实已复现、修复并给出红 / 绿（§3）；其余重点按 §2 核对通过；观察项 §4 不阻塞。修复只在审核分支上，待实现者拣选。

## 2. 核对结果

| 重点 | 核对（证据） | 结论 |
|---|---|---|
| (1) `M4-L12` 哪些会话能"运行代码" | Core：会话的 `AllowEvaluate` 在启动时定下；收窄或关闭授权会关闭该对话的全部调试会话，所以"收窄后再放宽"时只剩收窄期间启动的会话，它们在放宽前被读到（授权为关时每次读取都记下所列会话），被正确记为"之前"。放宽前在 `grant` 里再读一次 Core（含 Agent 刚启动的），之后才发授权；放宽之后才启动的会话不会被记（`DebugSessions.test.tsx`"lets only sessions started after the grant run code"）。`runsCode` 只在对话授权为开且未被记下时为真；Core 仍以 `notGranted` 拒绝时，`refusalOf` 读回授权：为开写"需要重新启动"并补记、为关写"需要授权"。项目重开（新 Core 引擎，调试 id 为 128 位随机值，不复用）无串号。**但**换宿主（Agent 面板换到别的对话再回来）时两个集合被清空：Core 仍拒绝代码的会话又可开"运行代码" | `F01` 已修；剩余竞态见 `O01`、`O02` |
| (2) `M4-L13` 分离提示 vs Core 清理值 | `disconnect` + 终止 → "程序已终止"；`disconnect` 不终止 → 分离；`detach`（只有 MCP / IntelliJ 适配器）→ 分离；`kill` → 强制结束。适配器 id 为 `lldb` 时分离提示加"lldb 启动的程序可能已随之结束"，其它适配器只写"调试器不再控制这个程序"，两句都不声称程序仍在。中英文一致。"7 次中 1 次结束"按 `/tmp/lcx-ui-probe` 下的运行核对属实：`08-41-56Z` 至 `09-04-36Z` 七次到达步骤 11，`08-41-56Z` 的 `alive: false`，其余六次 `alive: true`、`underApp: false` | 通过（`O05`） |
| (3) `M4-L14` 配置后仍报 `configuring` | 只对本窗口 `launch` 中 `ControlAndWait(configure)` 成功返回的会话（请求失败会抛出，不记）；只在 Core 说 `configuring` 时改写为 `running`，停住、结束、断开、关闭都照 Core 的词。Agent 的会话与另一窗口启动的照 Core。显示为"运行中"后开放的"暂停"Core 不按状态拦截，lldb 在 `configurationDone` 之后确实在运行；单步按钮只在停住时可用。换宿主再回来同样被清空，又回到"配置中"、暂停不可用 | `F01` 已修（`O06`） |
| (4) `M4-L15` 授权卡与 `debugTools` | 卡上写"完全访问"与受信任项目两项；Core 还要求运行开始时已授权（DESIGN §3.3 写明，卡上未写）。中文用词与权限选择器"完全访问"、设置"工作区信任"/"信任此项目"一致 | 通过（`O04`、`O07`） |
| (5) `M4-L16` `runId` | 人启动：Desktop 的 `ProgramDebugStart` 不带 `runId`，Core 快照无 `runId`；Agent 启动：`runDebugger.Start` 带本次运行的 `RunID`。`Transfer` 不改 `RunID`，所以接管后的 Agent 会话仍带 `runId` 并给"交还"；交还后 Agent 用同一运行可控制；该运行结束时 `CloseRun` 关闭它。人启动的会话不给"交还"。打包运行 `report.json` 步骤 16 / 17：`runId` 存在、接管后 `handBack: true` | 通过 |
| (6) 探针 runner 与假模型 | `kill`：只对某次 `host` 动作时为应用子孙、且此刻命令与当时一致的 pid；pid 复用成别的命令即拒绝；首次见到即记，不覆盖。`find` 同时匹配 `/tmp` 与 `realpath`。收尾：先停应用，再停仍在且命令未变的自有进程（只含 `host` 动作见过的，`O03`）。`[hold]`：`release()` 无人等时记一次、下一次留住立即放行；**运行结束时仍被留住的答复**：`close()` 不处理它，120 s 定时器与 5 s 心跳让 runner 进程在报告写完后再活至多 120 s，并在其后往 `fake-model.log` 写"hold timed out"。提交的报告：绝对路径只有 `bundle`、`bundleVersion.coreLocalPath`、`scenario` 三处，与此前 `m4-d1`、`m3-editor` 报告的形态与数量相同；`/private/tmp/lcx-ui-probe/...` 为一次性运行目录；没有密钥或令牌 | `F02` 已修 |
| (7) 文档与运行报告 | `report.json`：`result: pass`、21 步全部 `ok`；`bundleVersion.commit` `5767d03-dirty`、`coreLocal: true`。逐条对照 §5.2：`AC-D-04` 授权卡文案、授权读回；`AC-D-05`–`06` 行号、变量、帧、`(Return Value) 1`；`AC-D-07` 步骤 09 / 10 / 12（`i * 10 + total` = `10`）；`AC-D-08` `owner`/`epoch 1→2`/`runId`、`debug control epoch is stale`、"Disconnected"；`AC-D-09` 通知原文、终止后 pid 不在；`AC-D-10` "adapter exited unexpectedly"、控制台两行：均与报告一致。矩阵 48→55、82→75（`AC-D-04`–`10` 七条），总数 152 不变。**但** `AC-D-05` 一行写本次运行"没有 Hand Back to Agent"，而这次运行的探针包早于 `M4-L16`，提交的快照 `04-d2-paused-1440.png` 上该按钮清楚可见，步骤 04 当时也不断言它 | `F03` 已修（`O08`） |

## 3. 发现

| ID | 严重度 | 触发 / 影响 | 复现（改前失败） | 根因 | 修复 | 红 / 绿 | 提交 |
|---|---|---|---|---|---|---|---|
| D42P-IR-F01 | P2 | IDE 里调试对话 A：(a) 一个在"允许有副作用的求值"之前启动的会话，放宽后正确显示"需要重新启动"；(b) 一个本窗口无断点启动、在运行的 lldb 会话，Core 仍报 `configuring`，正确显示"运行中"。Agent 面板换到对话 B 再回到 A（宿主随之变化两次）：(a) 的"运行代码"重新可开，Core 仍以 `notGranted` 拒绝；(b) 回到"配置中"，暂停不可用，程序在跑却无法暂停，只能停止，直到它自己停住或结束——正是 `M4-L12` / `M4-L14` 要修的情形 | `DebugSessions.test.tsx`"keeps what it learnt of a host's sessions across a host change and back"：在 `s1` 放宽授权、启动并配置 `d2`，`rerender` 到 `s2` 再回 `s1`，期望 `{ d1: false, d2: "running" }`，改前得到 `{ d1: true, d2: "configuring" }` | `useProgramDebug` 在 `scope`（打开次数 + 宿主）变化的副作用里把 `beforeEvaluate` 与 `configured` 置空。两者描述的是 Core 的调试会话（按随机 `debugId`），同一个 hook 里的 `programs`、`sent`、`stops` 等按会话的记录也都不随宿主清空 | 不再在宿主变化时清空这两个集合（注释写明，与 `programs` 同理；`debugId` 不复用，项目重开也无串号） | 红：上列断言失败；绿：通过；`src/components/ide/debug` 9 文件 / 55 项通过 | `f87cb7a` |
| D42P-IR-F02 | P3（探针） | 场景在 `[hold]` 留住的调用放行之前失败（`m4-d2` 步骤 16 发出消息之后到步骤 17 `release` 之前的任一断言），runner 写完报告并 `shutdown()` 关闭假模型后，进程不退出：留住的答复仍持有 120 s 定时器与 5 s 心跳，直到超时才结束，然后往 artifacts 的 `fake-model.log` 写"hold timed out"（报告之后的日志） | 临时脚本 `/tmp/d42p-hold.mjs`：启动假模型，发一个 `[hold] [call debug_continue …]` 流式请求，收到首块后客户端断开（如同应用被停止），再 `close()`。改前：`timeout 15 node /tmp/d42p-hold.mjs` 退出码 124，`close()` 后仍有两个 `Timeout` 活动 | `close()` 只 `server.close()`，不处理 `waiting` 里的留住 | `close()` 先以 `"closed"` 结束每个留住（清定时器、销毁其连接），再关闭服务器与剩余连接；`hold` 的结果改为 `"released"` / `"timed out"` / `"closed"`，日志照写；README 写明 | 绿：同一脚本 228 ms 退出、日志"hold closed before debug_continue"；回归 `/tmp/d42p-hold2.mjs`：等待中的 `release()` 返回真且答复带调用，客户端仍连着时 `close()` 也在 0.5 s 内退出 | `f266c2f` |
| D42P-IR-F03 | P3（证据） | ACCEPTANCE §5.2 `AC-D-05` 以运行 `2026-11-28T09-04-36Z-m4-d2` 为证据写"没有'Hand Back to Agent'"，该运行的提交快照与之相反 | `verification/runs/2026-11-28T09-04-36Z-m4-d2/04-d2-paused-1440.png`：你自己启动的会话（"Controlled by you"）控制行下有"Hand Back to Agent"；`report.json` 步骤 04 的值没有 `handBack` 字段；该断言由其后的 `d1d572d` 加入；§5.4 也写明修复后的探针包重跑尚未进行 | 修复 `M4-L16` 后改写验收行时把预期结果写成了这次运行的结果 | `AC-D-05` 一行改为：本次运行早于 `M4-L16`，快照里仍有该按钮、当时不断言；修复后的证据目前只有 Vitest 红 / 绿与 Playwright 图版，打包重跑见 §5.4 | 文档：改前与提交的快照矛盾，改后一致 | `cede43c` |

## 4. 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 处置 / 建议 |
|---|---|---|---|
| D42P-IR-O01 | P3 | `M4-L12` 的剩余窗口：放宽前那次读取返回之后、Core 应用新授权之前启动的会话（Agent 恰在此刻启动），以及本窗口从未在授权为关时读到过的会话（另一窗口放宽了授权），不会被记；"运行代码"可开，Core 拒绝一次后 `refusalOf` 写对原因并补记。Core 的快照不带会话自己的 `AllowEvaluate`（`json:"-"`），Desktop 无法精确判断 | 记录；精确做法需要 Core 在快照里给出会话的权限（Core 侧需求） |
| D42P-IR-O02 | P3 | 反方向的更窄窗口：`ProgramDebugState` 先读授权再列会话，非原子；一次读到"授权关"的读取若在放宽之后才列出会话，且其间 Agent 刚启动了一个，该会话会被误记为"之前"（只会多写"需要重新启动"）；`act` 结束时 `nonce` 变化会丢弃仍在途的读取，窗口很小。读代码推断，未复现 | 记录；同 `O01`，Core 给出会话权限后可去掉推断 |
| D42P-IR-O03 | P3 | runner 收尾只停 `host` 动作见过的应用子孙；场景在第一次 `host` 动作之前失败时，调试器启动的程序是否随应用结束取决于应用自己的清理。README"Processes the app started that are still alive when the run ends are stopped with the app"比代码宽。`m4-d2` 的每个被启动的程序都在之后的 `host` 动作里被记下（步骤 04、12、14、17） | 记录；需要时在停应用前再快照一次子孙 |
| D42P-IR-O04 | — | 中文 `rdGrantBody` 用直引号 `"完全访问"`，同组词条用中文引号 `“…”` | 文案细节，留给实现者 |
| D42P-IR-O05 | P3 | 本补丁之前已有的 `rdCleanupKilled`"程序随之结束"同样是 Desktop 无从确认的断言（不终止时分离请求失败也会走 `kill`），与 `M4-L13` 的原则不一致 | 不在本次范围；建议与 `DEBUG-DETACH-001` 一起处理 |
| D42P-IR-O06 | — | Agent 自己配置过的 lldb 会话仍照 Core 显示"配置中"（DESIGN 已写，`CORE-REQ-15`）；接管一个 Agent 尚未配置的会话后（打包步骤 17 即此情形），人没有"配置"操作，只能停止 | 设计缺口，记录；随 `CORE-REQ-15` |
| D42P-IR-O07 | — | 授权卡未写"授权要在运行开始前给出"（Core 在运行开始时绑定调试工具）；DESIGN §3.3 已写 | 记录 |
| D42P-IR-O08 | — | `AC-D-04` 的"默认权限下 Agent 的 `debug_start` 被拒"与 `M4-L13` 的 7 次计数，证据在本机 `/tmp/lcx-ui-probe` 的开发运行里，未提交；本审核在本机核对了 7 次计数属实 | 记录；这类证据随机器清理会消失 |

## 5. 检查与结果（本审核实际执行）

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型（起点） | `cd frontend && npx tsc --noEmit -p .` | 通过 |
| Vitest 调试目录（起点） | `npx vitest run src/components/ide/debug` | 9 文件 / 54 项通过 |
| `F01` 红 | `npx vitest run src/components/ide/debug/DebugSessions.test.tsx`（加用例、未改代码） | 1 失败 / 9 通过：`expected { d1: true, d2: 'configuring' } to deeply equal { d1: false, d2: 'running' }` |
| `F01` 绿 | 同目录 + `tsc` | 9 文件 / 55 项通过；`tsc` 通过 |
| `F02` 红 / 绿 | `timeout 15 node /tmp/d42p-hold.mjs "$PWD"`；`node /tmp/d42p-hold2.mjs "$PWD"`；`node --check scripts/ui-probe/fake-model.mjs` | 改前退出码 124、2 个 `Timeout` 活动；改后 228 ms 退出、"hold closed"；放行与连接中关闭的回归通过 |
| Playwright | 本审核的 Vite `npx vite --port 34197 --strictPort --host 127.0.0.1`；`npx playwright test -c /tmp/pw-d42p.config.ts run-debug.spec.ts`（含 `F01` 修复） | 22 / 22 通过 |
| Vitest 全量（修复之后） | `cd frontend && npx vitest run` | 154 文件 / 1163 项通过 |
| 报告与运行核对 | `jq` 读 `report.json` 各步；查看 `04-d2-paused-1440.png`；逐个读 `/tmp/lcx-ui-probe/2026-11-28T08-41-*` 至 `09-04-36-*` 的报告 | 见 §2 (2)、(7) |
| 遗留进程 | `ps -axo pid,ppid,etime,command`，匹配 `lcx-ui-probe` / `lldb-dap` / `run.mjs` | 无 |
| 屏幕遮挡 | `swift /tmp/d42p-layers.swift`（`CGWindowListCopyWindowInfo`，layer 20–30） | "通知中心"layer 21 仍覆盖整个屏幕（1800 × 1169） |

## 6. 未做的事（限制）

- **没有重跑打包应用。** 通知中心的全屏窗口（layer 21）仍覆盖屏幕，步骤 03 的真实点击会被 runner 拒绝；按要求没有去关闭系统界面。因此 `M4-L16` 与 `F01` 的修复都没有打包证据，`F02` 只在假模型单独运行时验证，未在完整的 `m4-d2` 失败路径里验证。
- 没有运行真实 `lldb-dap`、Go 测试（本区间无 Go 改动）、VoiceOver、中文输入法与键盘 `fn` 相关的人工项（ACCEPTANCE §5.5）。
- 没有构建探针包、没有发出任何付费模型请求。
- `O01`、`O02` 是读代码得出的竞态，未复现。
