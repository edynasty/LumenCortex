# 模块 3 截图：IDE 的 Agent 面板（夹具数据）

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
