# 模块 2 截图：全部会话（生产组件 + 夹具数据）

这些是**生产组件**（`App` 整体，与打包应用同一份前端代码）在不同宽度与主题下的整窗截图。

> **数据是夹具，不是产品能力的证明。** 页面跑在 `frontend/visual.html` 上，Core 由内存里的 `frontend/src/visual/app-stub.ts` 代替（演示项目 `/Users/demo/Projects/lumencortex`，6 个会话，时间是固定的过去时刻，所以都显示"9 周前"；夹具会话没有 `agent` 字段，所以"智能体"列是空的，真实 Core 里由会话自己的值填写）。这些图回答"界面长什么样"。功能是否接通 Core，由打包应用探针 `m2-a1`（真实 WKWebView、真实 Go 适配层、真实 Core `v0.1.4`、本地假模型）证明，见 [../ACCEPTANCE.md](../ACCEPTANCE.md)；它的 WebKit 快照在 [../../verification/runs/](../../verification/runs/README.md)。

| 项 | 内容 |
|---|---|
| 生成 | `cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/sessions-screens.lab.ts` |
| 环境 | Chromium，1 倍像素，中文界面，`chrome=mac-inset`（交通灯不在网页里，图中是空位）；点击活动栏后让按钮失焦，模拟 WKWebView 点击不聚焦按钮（否则图里会多出活动栏的提示气泡） |
| 不是 | WKWebView 截图 |
| 生成时的代码 | `b565bd6` 之后（会话菜单的对象行保持悬停底色） |

| 文件 | 视图 | 宽 × 高 | 主题 | 状态 |
|---|---|---|---|---|
| `sessions-list-{1440,768,560}-{dark,light}.png` | 列表 | 1440 / 768 / 560 × 900 | 深 / 浅 | 1440：侧栏停靠，六列；失败与等待确认的行带"当前情况"。768：侧栏为抽屉，主区 < 760，智能体与模型两列隐藏。560：主区 < 600，只剩状态、会话、最近活动 |
| `sessions-board-1440-dark.png` / `-light.png` | 看板 | 1440 × 900 | 深 / 浅 | 四列；"待启动"为空列 |
| `sessions-board-560-dark.png` | 看板 | 560 × 900 | 深 | 列保持 232 的最小宽度，看板横向滚动 |
| `sessions-no-match-1440-light.png` | 列表 | 1440 × 900 | 浅 | 过滤后为空："没有符合条件的会话"与"清除筛选" |
| `sessions-menu-1440-dark.png` / `-light.png` | 列表 | 1440 × 900 | 深 / 浅 | 在第二行上右键：会话菜单在指针处，对象行保持悬停底色，行尾"…"显示 |
