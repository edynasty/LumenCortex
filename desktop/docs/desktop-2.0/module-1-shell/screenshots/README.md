# 模块 1 截图：生产界面（夹具数据）

这些是**生产组件**（`App` 整体，与打包应用同一份前端代码）在验收矩阵要求的宽度与主题下的整窗截图。

> **数据是夹具，不是产品能力的证明。** 页面跑在 `frontend/visual.html` 上，Core 由内存里的 `frontend/src/visual/app-stub.ts` 代替：项目、对话、文件树、Git 状态、差异都是 `fixture-data.ts` 与 `app-stub.ts` 里按 Core 线上格式写的固定数据（演示项目 `/Users/demo/Projects/lumencortex`）。少数操作（新对话、暂存 / 取消暂存等）只改这份内存副本。这些图回答"界面长什么样"，不回答"功能是否接通 Core"。后者由打包应用探针（真实 WKWebView + 真实 Go 适配层 + 真实 Core v0.1.4，见 [verification/UI_PROBE.md](../../verification/UI_PROBE.md)）与 [ACCEPTANCE.md](../ACCEPTANCE.md) 证明。

| 项 | 内容 |
|---|---|
| 生成 | `cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/screens.lab.ts` |
| 环境 | Chromium，1 倍像素（整窗图保持体积小；2 倍的局部见 [设计实验](../../design-lab/README.md)），`reducedMotion: reduce`，中文界面，`chrome=mac-inset`（为 macOS 交通灯留出位置；交通灯本身不在网页里，图中是空位） |
| 不是 | WKWebView 截图。打包应用的 WebKit 快照随探针运行生成在运行目录里；验收记录引用的那些复制在 [verification/runs/](../../verification/runs/README.md) |
| 重新生成 | 2026-11-25 在 `LC-D12` / `LC-D14` 之后重新生成：IDE 的三组图右侧多了 Agent 面板（新对话），终端只在编辑器区之下；Agents 与欢迎页的图与之前逐字节相同。2026-11-26 / 27（S2-R）：`agents-thread-*` 的活动栏不再有"智能体""插件"（`RC-DEL-03`）；新增设置与 1440 宽首页 4 张；IDE 两张图只有模式开关边缘 2×2 像素的抗锯齿差异，保留原文件 |

| 文件 | 页面 | 宽 × 高 | 主题 | 状态 |
|---|---|---|---|---|
| `welcome-zh-dark-1280.png` / `welcome-zh-light-1280.png` | 欢迎页（没有打开项目） | 1280 × 760 | 深 / 浅 | 最近项目的第一项目录已删除，置灰并标"目录不存在" |
| `agents-thread-1440-dark.png` / `agents-thread-1440-light.png` | Agents：对话 | 1440 × 900 | 深 / 浅 | 打开三个对话 Tab，最后一个在前 |
| `agents-home-560-dark.png` | Agents：首页（输入优先） | 560 × 900 | 深 | 窄窗：侧栏为抽屉，模式开关只留图标，终端 / 活动面板开关收进"更多" |
| `ide-explorer-terminal-1440-dark.png` / `-light.png` | IDE：资源管理器 + 编辑器组 + 终端 | 1440 × 900 | 深 / 浅 | `runtime.go` 固定、`README.md` 预览；文件编辑器说明读写需要 `CORE-REQ-02` |
| `ide-scm-diff-1440-dark.png` / `-light.png` | IDE：源代码管理 + 差异编辑器 | 1440 × 900 | 深 / 浅 | 打开一个已修改文件的差异（Core `GitDiff` 的格式） |
| `ide-explorer-560-light.png` | IDE：窄窗 | 560 × 900 | 浅 | 侧栏抽屉里的资源管理器 |
| `agents-home-1440-light.png` | Agents：首页（输入优先） | 1440 × 900 | 浅 | 提问用页面标题字号 `--text-xl`（`RC-DEL-03`） |
| `settings-general-1440-dark.png` / `-light.png` | 设置：通用 | 1440 × 900 | 深 / 浅 | 分组导航、标题行的搜索框、小节旁的作用域标签、并发数的保存条（无修改） |
| `settings-search-1440-dark.png` | 设置：搜索结果 | 1440 × 900 | 深 | 查询"智能体"：结果按匹配度排序，每条写出所在分页、生效时机与作用域 |
