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

## 首页（A2-2）

生成：`cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/home-screens.lab.ts`。环境同上。夹具同上（6 个会话，2 个需要你：失败与等待确认；`?sessions=none` 时项目里没有会话）。顶部的"未受信任配置"提示是夹具项目自带的，不属于首页设计。

| 文件 | 宽 × 高 | 主题 | 状态 |
|---|---|---|---|
| `home-{1440,768,560}-{dark,light}.png` | 1440 / 768 / 560 × 900 | 深 / 浅 | 输入框在上部，其下"需要你 2"与"继续"（4 行），每行状态图标、标题、状态词、当前情况、时间；1440 侧栏停靠，侧栏"需要你"组与首页同两项；768 与 560 侧栏为抽屉，当前情况先截断，时间保留 |
| `home-empty-1440-dark.png` / `-light.png` | 1440 × 900 | 深 / 浅 | 新项目：没有分区，输入块垂直居中（与 A2-2 之前相同），侧栏"还没有会话" |
| `home-focus-1440-dark.png` | 1440 × 900 | 深 | 键盘：焦点在"需要你"的第二行（`↓` 从第一行移来），焦点环沿行的圆角 |

## 收件箱（A2-3）

生成：`cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/inbox-screens.lab.ts`。环境与夹具同上；先点 IDE 分段，再点 Agents 分段上的徽标。夹具的 Core 对确认立即回应，"确认中"一图把夹具的 `ApproveWorkflowGate` 换成不返回的调用来定住这一刻。真实 Core 上的同一流程见打包应用探针 `m2-a3`（[../ACCEPTANCE.md](../ACCEPTANCE.md)）。

| 文件 | 宽 × 高 | 主题 | 状态 |
|---|---|---|---|
| `inbox-{1440,560}-{dark,light}.png` | 1440 / 560 × 900 | 深 / 浅 | IDE 在前，收件箱挂在 Agents 徽标下方：标题"需要你 2"；等待确认的行分两行（第二行是闸门标题"Apply migration 0007_session_tags"），右侧"确认并继续"；失败的行一行，只能打开；底部"在 Agents 中查看全部"。560 时弹出层贴窗口内侧，标题先截断，状态词与时间保留 |
| `inbox-badge-hover-1440-dark.png` | 720 × 120（裁切） | 深 | 指针在徽标上：徽标加一圈同色描边，分段本身不变 |
| `inbox-approving-1440-light.png` | 1440 × 900 | 浅 | 按下后：按钮"正在确认…"，半透明、不可重复触发，闸门标题保留 |

## Inspector 主体与钉住（A2-4）

生成：`cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/inspector-pin-screens.lab.ts`。环境与夹具同上；中文界面，Inspector 在"运行"分页。夹具里 A = "Provider settings refactor"（有一个子 Agent），B = "Provider settings in tasks"。真实 Core 上的同一流程（含命令在 A 的工作树里执行、重启后保留）见打包应用探针 `m2-a4`（[../ACCEPTANCE.md](../ACCEPTANCE.md) §6）。

| 文件 | 宽 × 高 | 主题 | 状态 |
|---|---|---|---|
| `inspector-following-1440-{dark,light}.png` | 1440 × 900 | 深 / 浅 | A 在前，未钉住：标题区下方的主体条写 A 的标题，次要文字色、无底色，右端图钉未按下；运行分页有模型、权限、步数与终端 |
| `inspector-pinned-1440-{dark,light}.png` | 1440 × 900 | 深 / 浅 | 钉住 A 后 B 在前：主体条加强调色浅底，"已钉住"后是 A 的标题（链接），图钉按下；运行分页不显示输入框的设置，改为一句说明；子 Agent 是 A 的 |
| `inspector-pinned-768-light.png` | 768 × 900 | 浅 | 同上，Inspector 是窗口右侧的抽屉 |

## 交付清单（A2-5）

生成：`cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/delivery-screens.lab.ts`。环境与夹具同上；会话"Provider settings refactor"在运行中、在自己的工作树里，"变更"视图在前。夹具：工作树干净、没有冲突、2 个提交可以应用；必需检查 2 项中 1 项满足（`go-test` 失败），另有可选的 `lint` 与一个被忽略的检查名；剩余义务 2 项。真实 Core 上的被阻止 → 刷新 → 应用流程见打包应用探针 `m2-a5`（[../ACCEPTANCE.md](../ACCEPTANCE.md) §7）。

| 文件 | 宽 × 高 | 主题 | 状态 |
|---|---|---|---|
| `delivery-1440-{dark,light}.png` | 1440 × 900 | 深 / 浅 | 标题"交付清单 满足 3 · 未满足 2"，旁注"运行中，结论会变化"；五行各一个结论词与图标形状（勾 / 叉），来源在右；未满足的两行默认展开（检查逐项、义务名）；"应用到主工作区"在交接一行，运行中不可用；下方仍是文件列表与差异 |
| `delivery-1440-light-en.png` | 1440 × 900 | 浅 | 同上，英文：Met / Not met、"Running: conclusions may change"；最长的标签"Can apply to main workspace"不截断 |
| `delivery-768-light.png` | 768 × 900 | 浅 | 布局与 1440 相同（清单容器仍宽于 559px 的断点）：每行一行，来源在右；文件列表与差异并排，路径从左截断 |
| `delivery-560-dark.png` | 560 × 900 | 深 | 标签、结论、来源各一行；清单最多占视图高度的 40%，其余在清单内部滚动（截图停在第四行），文件列表与差异不被挤掉 |
