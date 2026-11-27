# 模块 2：Agents 工作区 · 验收

> 设计见 [DESIGN.md](DESIGN.md)（§11 切片与验收）；实现见 [IMPLEMENTATION.md](IMPLEMENTATION.md)。`AC-` 编号的完整定义见 [../LC_DESKTOP_ACCEPTANCE_CRITERIA.md](../LC_DESKTOP_ACCEPTANCE_CRITERIA.md)。
> 三类证据分开记录，互不替代：自动化（Vitest / Playwright-Chromium）、打包应用探针（真实 WKWebView + 真实 Go 适配层 + 真实 Core `v0.1.4` + 本地假模型，方法见 [../verification/UI_PROBE.md](../verification/UI_PROBE.md)）、OWNER_CHECK（执行环境做不到，需要 Owner 在打包应用里亲手确认）。结果取值同 [../module-1-shell/ACCEPTANCE.md](../module-1-shell/ACCEPTANCE.md) §1。

## 1. A2-1 全部会话

### 1.1 设计要求的验收（DESIGN §11）

| 要求 | 自动化 | 探针（打包应用，`m2-a1`） | 证据 |
|---|---|---|---|
| `sessionPhase` 全表：每个 Core 状态 × 本进程是否在跑 → 阶段、文件夹 | PASS（`lib/session-phase.test.ts`，12 行表 + 色调） | — | |
| 侧栏分组在重构前后对同一输入逐项相同 | PASS（一次性对照，未入库：`a9a5a59^` 的 `buildSidebarGroups` 与当前实现，9 种状态含空与未知 × 5 种元数据（置顶 / 归档 / 子会话）× 3 组"本进程在跑"，45 个会话的输出 JSON 逐字节相同；结果覆盖 9 种文字 / 色调组合）；常驻的是 `app/presentation-model.test.ts` | — | 本文 §3 |
| `mergeSessions`：按 id 去重、新旧、删除规则 | PASS（`sessions-model.test.ts`） | PASS：步骤 05 运行结束后卡片从"进行中"移到"已结束"，期间 `ListSessions` 调用 0 次 | |
| 位置编码往返与历史规则（文件夹 / 视图进历史，搜索 / 排序替换当前位置） | PASS（`route-tabs.test.ts`、`useSessionsPage.test.tsx`） | PASS：步骤 07 回到 Tab 时仍是看板 | |
| 文件夹计数、列表排序、看板列、空 / 错 / 加载、键盘 | PASS（`sessions-model.test.ts`、`useSessionsPage.test.tsx`） | PASS：步骤 03 计数（全部 4、需要你 1、进行中 1、待启动 1、已结束 1、已归档 0）且"需要你"与活动栏徽标相同；步骤 04 四列与各自的卡片 | |
| 截图：1440 / 768 / 560 × 深浅 | PASS（夹具，Chromium，[screenshots/](screenshots/README.md)：列表 3 宽 × 2 主题、看板 1440 × 2 与 560 深、无匹配、会话菜单 × 2） | WebKit 快照见运行记录 | |
| 真实 Core 里建会话，全部会话全部列出，状态与侧栏一致 | — | PASS：步骤 02 经 Core 建 4 个会话（结束 / 失败 / 待启动 / 运行中，`GetSession` 核对），步骤 03 四行、各在其状态的阶段 | |
| 打开一张卡片进入会话 | — | PASS：步骤 05 真实鼠标点击失败会话的卡片；步骤 06 它的 Tab 在前、消息已画出 | |

### 1.2 会话菜单与键位（DESIGN §3.4、§10）

| 要求 | 自动化 | 探针 | 备注 |
|---|---|---|---|
| 右键在指针处打开会话菜单，四项与侧栏相同，焦点在第一项，对象行保持悬停底色 | PASS（`visual-tests/app.spec.ts` "right-click opens the session menu…"；去掉底色规则时红：`rgba(0, 0, 0, 0)`） | PASS：步骤 09–10 真实右键；WebKit 自己的上下文菜单（重新载入、检查元素）没有出现；底色在 WebKit 里也不同于普通行 | |
| 菜单里点"归档"经 Core `UpdateSessionUI` 生效，会话离开"全部"进入"已归档" | — | PASS：步骤 11 真实点击；Core 的元数据 `ui.archived = true` | |
| `⇧F10` 在行下方、左缘对齐打开同一菜单；`Escape` 关闭，焦点回到行 | PASS（`useSessionsPage.test.tsx`） | PASS：步骤 12–13 真实按键（`⇧F10` 带 fn，与键盘功能键一致） | |
| `⌘F` 在页面在前时聚焦搜索框 | PASS | PASS：步骤 07 真实 `⌘F`，步骤 08 焦点在搜索框；查询把看板缩到唯一匹配 | WKWebView 没有自己的查找，原生菜单不占用 `⌘F` |
| 窄主区按容器宽度隐藏列 | PASS（截图 768 / 560） | PASS：步骤 08 窗口 700 宽（侧栏为抽屉），表头只剩状态、会话、运行位置、最近活动，无横向溢出 | |

### 1.3 `AC-` 条目

| 验收 | 本切片的结果 | 说明 |
|---|---|---|
| AC-V-07 状态六处一致 | 部分 PASS | 侧栏、全部会话列表、看板、Focus Pulse、源代码管理的 Worktree 行用同一个 `sessionPhase`；探针核对了列表、看板与活动栏徽标。首页（A2-2）与 Inspector（A2-4）尚未实现，六处的完整核对随 A2-4 |
| AC-A-05 看板随状态换列 | 部分 PASS | 运行中 → 已结束（步骤 05）在真实 Core 里换列。"等待放行"一列的实时换列 PENDING：要一个停在工作流闸门的会话，随 A2-3 的探针执行。卡片不可拖动：卡片是按钮，没有拖放处理 |
| AC-A-06 列表与看板同一组过滤 | PASS（自动化） | 两个视图读同一份过滤结果（`sessions-model.ts`）；探针步骤 08 在看板上过滤 |
| AC-A-07 多选归档与撤销 | N/A | A2-1b |

## 2. 运行记录

完整的运行目录与报告见 [../verification/runs/README.md](../verification/runs/README.md)。探针包 `b565bd6-dirty`（07:16Z）：未提交的已跟踪文件只有本模块的 `DESIGN.md`，应用代码与场景即 `b565bd6`。

| 时间（UTC） | 构建 | 场景 | 结果 | 记录 |
|---|---|---|---|---|
| 07:20 | `b565bd6` | `m2-a1` | PASS 13 / 13 | `2026-11-27T07-20-38Z-m2-a1`（7 张 WebKit 快照） |
| 07:16–07:20 | 同上 | `smoke`、`m1-s0`、`m1-s2`、`m1-s2r`、`m1-r3`、`m1-s3`、`m1-s4`、`m1-s5`、`m3-panel` | PASS，全部步骤 | 同目录下 9 份报告 |
| 07:21–07:27 | 同上 | `m1-s4` 再跑 5 次（后 2 次带拖动诊断） | PASS 5 / 5 | `M2-L04`：该包上 `m1-s4` 共 6 / 6 |
| 07:02–07:10 | `e5fe078`（修正前） | `m1-s2r`、`m1-s4` | FAIL，已处理：`M2-L02`、`M2-L03` 是场景缺陷，已改；`M2-L04` 见下 | `…-fail` 四份报告 |

**`M2-L04`（未定因，开放）**：`e5fe078` 包上 `m1-s4` 跑了 4 次，其中 2 次步骤 07 的真实拖动之后侧栏宽度为 0 与 267（应约 344）；`b565bd6` 包上 6 / 6 通过。两次失败都在 07:04–07:10 之间，同一时段另一次运行被"搜狗输入法"的浮窗挡住而拒绝点击，输入法浮窗是可能的干扰源，但没有证据。A2-1 没有改 `ResizeHandle` 与侧栏布局。步骤 07 现在记下拖动柄收到的每个指针事件，步骤 08 报告"按下 / 移动次数与起止 x / 松开"，下一次失败能区分"事件没到"（探针或系统）与"事件到了、宽度没跟上"（应用）。复现时由本模块负责处理。

**OWNER_CHECK**：在打包应用里用触控板与鼠标各右键一次会话行（菜单在指针处、行保持底色）；`⇧F10` 在实体键盘上（不按 fn 时 F10 若是媒体键，需 fn + ⇧F10）。

## 3. 一次性对照的方法

`a9a5a59` 把侧栏分组从私有的 `isRunningElsewhere` / `sessionStatusLabel` 分支改为调用 `sessionPhase`。对照方法：把 `a9a5a59^` 的 `frontend/src/app/presentation-model.ts` 原样复制到 `frontend/src/` 下的临时目录，与当前实现对同一输入各调用一次 `buildSidebarGroups`，比较 `JSON.stringify` 的结果；再确认输出覆盖了足够多的分支（36 个顶层线程，9 种"文字 / 色调"组合），避免两边都输出空数组而"相同"。对照文件用完即删，没有入库：它锁定的是一次重构的等价，以后的有意修改不该被它拦住。
