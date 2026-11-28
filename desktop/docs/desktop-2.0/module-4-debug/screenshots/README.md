# 模块 4：调试 — 截图

Playwright（Chromium）对 `visual.html`（生产 App + `src/visual/app-stub.ts` 的内存 Core）。夹具：示例会话"Provider settings refactor"的子 Agent `reviewer` 停在第 2 步 `read_file` 的工具调用之前，原因是暂停点 `pp-review`；本机保存的计划里有该点（启用）与"交付之前"（未启用），与运行的表一致，所以不提示"应用到本次运行"。夹具数据，不是真实运行；真实 Core 的同一视图见打包应用验收（ACCEPTANCE.md）。

| 文件 | 尺寸 | 主题 | 内容 |
|---|---|---|---|
| `agent-debug-paused-1440-{light,dark}.png` | 1440 × 900 | 浅 / 深 | 时间线三栏，右栏 `reviewer` 详情：边界条"Stopped: Before a tool call · read_file · step 2"、原因"Pause point “Before a tool call · only read_file”"；一行按钮：继续（主按钮）、"Next boundary"与 `⌄` 的分体按钮；其下取消 / 重试、"下一轮开始时暂停"、暂停点（2） |
| `agent-debug-paused-1440-dark-zh.png` | 1440 × 900 | 深 | 同上，中文 |
| `agent-debug-paused-560-{light,dark}.png` | 560 × 900 | 浅 / 深 | 一栏：详情覆盖事件列表，边界条与分体按钮一行 |
| `agent-debug-step-menu-1440-{light,dark}.png` | 裁切 380 × 420 | 浅 / 深 | "Step to"菜单展开：Model reply / Tool end / Next request，每项下面完整写出停在哪里；菜单以分体按钮右缘为终点向左展开 |

重拍：在 `frontend/` 起 `npm run dev`，`visual-tests/timeline.spec.ts` 的"a paused agent's detail…"场景是同一组状态的断言。
