# 模块 1：Application Shell — 验收

> 验收条目的完整定义见 [../LC_DESKTOP_ACCEPTANCE_CRITERIA.md](../LC_DESKTOP_ACCEPTANCE_CRITERIA.md)（`AC-` 编号）。本文记录模块 1 的条目**如何执行、何时执行过、结果与证据**。
> 三类证据分开记录，互不替代：自动化测试（Vitest / Go / Playwright-Chromium）、打包应用内的探针验收（真实 WKWebView + 真实 Go 适配层 + 真实 Core，方法见 [../verification/UI_PROBE.md](../verification/UI_PROBE.md)）、需要 Owner 亲手确认的项（OWNER_CHECK）。

## 1. 结果取值

| 取值 | 含义 |
|---|---|
| PASS | 按所列方式执行过并通过，证据可查 |
| FAIL | 执行过，未通过（附现象；修复后重新执行并保留两次记录） |
| PENDING | 尚未执行 |
| OWNER_CHECK | 执行环境做不到（见 §4），需要 Owner 在打包应用里亲手确认 |
| N/A | 该切片不涉及 |

## 2. S0（Tab、导航、键位、活动栏、切换项目确认）

"探针"列是打包应用内的执行结果；"自动化"列是 Chromium / jsdom 下的结果。

| 验收 | 内容 | 自动化 | 探针（打包应用） | 备注 |
|---|---|---|---|---|
| AC-T-01 | 依次打开 3 个对话 → 3 个对话 Tab + 首位 Tab | PASS（Vitest、Playwright） | PENDING | |
| AC-T-02 | 再次打开已打开的对话 → 聚焦已有 Tab | PASS | PENDING | |
| AC-T-03 | 关闭活动 Tab → 最近使用的 Tab 变为活动 | PASS | PENDING | |
| AC-T-04 | 首位 Tab 不可关闭 | PASS | PENDING | |
| AC-T-05 | 只剩首位 Tab 时 `⌘W` → 隐藏窗口、不退出、Dock 可恢复 | PASS（桩里计数 `HideWindow`） | PENDING（探针可验证调用了 `HideWindow` 且进程未退出） | 真实的 `⌘W` 按键与 Dock 恢复：OWNER_CHECK |
| AC-T-06 | 关闭空闲对话的 Tab → 对话仍在、内容完整 | PASS | PENDING | |
| AC-T-07 | 运行中的对话关闭 Tab 后继续运行，重开看到期间的全部消息；无确认框 | PASS（仅状态层） | PENDING（用本地假模型的慢速流验证） | 这是"真实业务"类条目，必须在打包应用里跑 |
| AC-T-08 | 连续 `⇧⌘T` 按相反顺序恢复；已删除的对话被跳过 | PASS | PENDING | |
| AC-T-09 | 固定的 Tab 不被"关闭其它 / 全部关闭"影响 | PASS | PENDING | |
| AC-T-10 | 溢出：收窄 → 滚动 → "全部标签页"；活动 Tab 可见 | PASS（四个宽度、两套主题） | PENDING | |
| AC-T-11 | Tab 条的键盘操作 | PASS | PENDING（合成按键） | VoiceOver 朗读：OWNER_CHECK |
| AC-T-12 | 删除已打开的对话 → Tab 被移除、不可重新打开 | PASS | PENDING | 说明性提示条未实现（见实现记录 §3.2） |
| AC-N-01 | 对话 ↔ 变更 的后退 / 前进；不影响别的 Tab | PASS | PENDING | |
| AC-N-02 | 后退 / 前进到头：按钮置灰、位置不变 | PASS | PENDING | |
| AC-N-03 | 每个默认键位在其上下文内触发、上下文外不触发 | PASS（解析与监听器的单元测试） | PENDING（合成按键，见 §4） | 真实按键、输入法：OWNER_CHECK |
| AC-N-04 | 终端获得焦点时只有白名单键被应用处理 | PASS | PENDING（合成按键） | 同上 |
| AC-N-05 | 命令面板：输入、执行、关闭、焦点返回 | PASS | PENDING | |
| AC-N-06 | 原生菜单的新增项与快捷键等价、标题随语言变化 | PASS（Go 测试：结构、加速键、每项只发一个命令） | PENDING（探针从菜单命令入口触发，验证前端收到并只执行一次） | 菜单栏的实际外观与真实加速键：OWNER_CHECK |
| AC-S-09 | 分隔条的范围、双击复位、键盘调整 | PASS（改动前已有的视觉测试） | PENDING | |
| AC-S-10 | 1180 / 820 / 560 下侧栏与 Inspector 的停靠 / 抽屉 | PASS | PENDING（探针调整窗口尺寸后截图） | |
| AC-A-14 | 有运行时切换项目 → 确认；取消则不变 | PASS | PENDING（假模型慢速流 + 第二个夹具项目） | |
| AC-P-01 | 退出并重启后 Tab、顺序、固定、活动 Tab 恢复 | PASS（Chromium 重新加载） | PENDING（探针重启应用进程） | |
| AC-P-02 | 两个项目各自恢复自己的 Tab | PASS（Vitest） | PENDING | |
| AC-P-03 | 失效 / 损坏的保存数据被静默丢弃 | PASS（Vitest） | PENDING | |
| AC-P-04 | 保存的数据不含对话内容、文件内容、凭据；不超上限 | PASS（Vitest） | PENDING（读取真实 `localStorage` 内容核对） | |
| AC-X-01 | 不用指针完成主要流程 | 部分（组件级） | PENDING（合成按键） | |
| AC-X-02 | `F6` 区域循环 | 未实现（S4） | N/A | |
| AC-X-03 | VoiceOver 对 Tab 条、活动栏、菜单的朗读 | 角色与名称有断言 | OWNER_CHECK | |
| AC-V-01 | 四个宽度 × 两套主题 × 中英文无溢出 / 重叠 | PASS（英文界面） | PENDING（探针截图，含中文界面） | |
| AC-M-01–03 | 只用既有时长 Token；减少动态效果；关闭无动画 | PASS（架构测试 + 视觉测试全程减少动态效果） | PENDING（探针在**未**开启减少动态效果下截图序列） | 帧率（`AC-M-04`）不在本切片 |

## 3. 执行记录

每次执行追加一行；失败的执行保留。

| 日期 | 方式 | 基线提交 | 环境 | 结果摘要 | 证据 |
|---|---|---|---|---|---|
| 2026-11-24 | 自动化：`npm run build`、`npm run test`、`go build/vet/test`、`npm run visual:test`、`scripts/build-macos.sh`（含 `--version`、`--self-check`） | `fd79dc2` | macOS 27.0.1（arm64）；Node 24.20；Go 1.26.5；Playwright Chromium | Vitest 90 文件 / 604 测试通过；Go 2 个包通过；Playwright 117 通过；打包与自检通过。**应用界面未被启动** | 实现记录 §3.4 |

## 4. 执行环境的限制（决定哪些条目只能是 OWNER_CHECK）

本任务的执行进程在这台机器上：**可以**截屏（`CGPreflightScreenCaptureAccess = true`）、**不可以**向其它进程发送键盘鼠标事件（`CGPreflightPostEventAccess = false`）、**没有**辅助功能权限（`AXIsProcessTrusted = false`）。因此：

| 能在打包应用里验证的 | 不能、需要 Owner 的 |
|---|---|
| 真实 WKWebView 的布局、样式、主题、字体渲染（截图） | 真实键盘事件经 AppKit 菜单加速键的路径（`⌘W`、`⌘T` 等按下去的那一下） |
| 真实 Go 适配层与真实 Core 的行为：会话、消息、运行、持久化、重启恢复 | 输入法组合输入期间的按键行为 |
| 前端收到菜单命令后的行为（从菜单命令入口触发） | 系统是否拦截 `⌃Tab` 等组合键 |
| 网页层的按键处理（合成的 `KeyboardEvent`，覆盖键位解析、上下文条件、模态层规则） | VoiceOver 的实际朗读 |
| `HideWindow` 被调用且进程存活 | Dock 图标点击后窗口恢复 |
| | 真实模型（付费）下的运行；探针使用本地假模型 |

需要 Owner 确认的清单（保持更新）：

1. 按下 `⌘W`：关闭 Tab；只剩"新对话"时隐藏窗口；点击 Dock 图标恢复；任何情况下不退出。
2. 按下 `⌘T`、`⇧⌘T`、`⌘J`、`⌘1`–`⌘9`、`⌘[` / `⌘]`、`⌃Tab`、`⌥⌘←/→`：各自生效且只生效一次。
3. 菜单栏"文件 / 视图"里的新增项及其中英文标题。
4. 中文输入法组合输入时，上述快捷键不误触发。
5. 终端获得焦点时，`⌘1` 等不切换 Tab，字符进入 Shell。
6. VoiceOver 朗读 Tab 条（标题、状态、已固定）与右键菜单。
