# 模块 3 截图：IDE 的 Agent 面板与工作树系留（夹具数据）

这些是**生产组件**（`App` 整体，与打包应用同一份前端代码）的整窗截图。

> **数据是夹具，不是产品能力的证明。** 页面跑在 `frontend/visual.html` 上，Core 由内存里的 `frontend/src/visual/app-stub.ts` 代替（演示项目 `/Users/demo/Projects/lumencortex`）。编辑器区显示"暂时无法显示文件内容"是真实的产品状态：读文件需要 `CORE-REQ-02`。面板接通真实 Core 的证明是打包应用探针，见 [../ACCEPTANCE.md](../ACCEPTANCE.md) 与 [../../verification/runs/](../../verification/runs/README.md) 里的 WKWebView 快照。

| 项 | 内容 |
|---|---|
| 生成 | `cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/ide-panel-screens.lab.ts` |
| 环境 | Chromium，1 倍像素，中文界面，`chrome=mac-inset`（为交通灯留出位置；交通灯不在网页里） |

| 文件 | 宽 × 高 | 主题 | 状态 |
|---|---|---|---|
| `ide-panel-new-1440-light.png` | 1440 × 900 | 浅 | 第一次进入 IDE：面板停靠在新对话上（说明、最近的对话）；编辑器预览 `README.md` |
| `ide-panel-thread-1440-dark.png` / `-light.png` | 1440 × 900 | 深 / 浅 | 面板开着两个对话，活动的一个在运行；终端打开，只在编辑器区之下（`LC-D14`） |
| `ide-panel-1024-light.png` | 1024 × 900 | 浅 | 停靠的最小宽度 |
| `ide-panel-drawer-768-dark.png` | 768 × 900 | 深 | 窄窗：`⌘L` 以抽屉打开面板 |
| `ide-panel-drawer-560-light.png` | 560 × 900 | 浅 | 最窄窗口的抽屉 |
| `ide-panel-thread-1920-dark.png` | 1920 × 1080 | 深 | 宽屏：面板保持 420，编辑器区占用其余宽度 |

## 工作树系留（`INN-TETHER`，DESIGN §4）

| 项 | 内容 |
|---|---|
| 生成 | `cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/tether-screens.lab.ts` |
| 夹具 | "Provider settings refactor"在工作树 `lumencortex/demo` 里运行（夹具的会话运行时）；"运行时读不到"一张在页面里把夹具的 `GetSessionRuntime` 换成抛错 |
| 真实 Core 的对照 | 打包应用探针 `m3-tether` 的快照（WebKit 网页快照），见 [ACCEPTANCE.md](../ACCEPTANCE.md) §5 |

| 文件 | 宽 × 高 | 主题 | 状态 |
|---|---|---|---|
| `tether-follow-1440-dark.png` / `-light.png` | 1440 × 900 | 深 / 浅 | 跟随：检出段写分支并带链接标记，资源管理器标题写同一分支；终端在该工作树启动，标签写分支 |
| `tether-menu-1440-light.png` | 1440 × 900 | 浅 | 检出菜单："跟随当前会话"与当前工作树带对勾，指针停在"项目检出"上（悬停与选中不同画法，`M3-L07`） |
| `tether-pinned-1440-dark.png` | 1440 × 900 | 深 | 固定在项目检出：检出段带图钉；运行中的终端仍在工作树，标签加"≠ IDE" |
| `tether-failed-1440-dark.png` | 1440 × 900 | 深 | 会话运行时读不到：检出不变，检出段带警告图标（原因在悬停说明里，原生提示不进截图） |
| `tether-820-light.png` | 820 × 900 | 浅 | 窄窗：检出段最宽 168px，模式标记隐藏 |
| `tether-560-dark.png` | 560 × 900 | 深 | 最窄窗口：检出段仍在，分支名截断 |
