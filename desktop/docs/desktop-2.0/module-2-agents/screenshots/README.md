# 模块 2 截图：全部会话（生产组件 + 夹具数据）

这些是**生产组件**（`App` 整体，与打包应用同一份前端代码）在不同宽度与主题下的整窗截图。

> **数据是夹具，不是产品能力的证明。** 页面跑在 `frontend/visual.html` 上，Core 由内存里的 `frontend/src/visual/app-stub.ts` 代替（演示项目 `/Users/demo/Projects/lumencortex`，6 个会话，时间是固定的过去时刻，所以都显示"9 周前"；夹具会话没有 `agent` 字段，所以"智能体"列是空的，真实 Core 里由会话自己的值填写）。这些图回答"界面长什么样"。功能是否接通 Core，由打包应用探针 `m2-a1`（真实 WKWebView、真实 Go 适配层、真实 Core `v0.1.4`、本地假模型）证明，见 [../ACCEPTANCE.md](../ACCEPTANCE.md)；它的 WebKit 快照在 [../../verification/runs/](../../verification/runs/README.md)。

| 项 | 内容 |
|---|---|
| 生成 | `cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/sessions-screens.lab.ts` |
| 环境 | Chromium，1 倍像素，中文界面，`chrome=mac-inset`（交通灯不在网页里，图中是空位）；点击活动栏后让按钮失焦，模拟 WKWebView 点击不聚焦按钮（否则图里会多出活动栏的提示气泡） |
| 不是 | WKWebView 截图 |
| 生成时的代码 | 列表与菜单：A2-1b（表头与每行多了选择列）；看板与无匹配：`b565bd6` 之后，A2-1b 重截后字节不变 |

| 文件 | 视图 | 宽 × 高 | 主题 | 状态 |
|---|---|---|---|---|
| `sessions-list-{1440,768,560}-{dark,light}.png` | 列表 | 1440 / 768 / 560 × 900 | 深 / 浅 | 1440：侧栏停靠，六列；失败与等待确认的行带"当前情况"。768：侧栏为抽屉，主区 < 760，智能体与模型两列隐藏。560：主区 < 600，只剩状态、会话、最近活动 |
| `sessions-board-1440-dark.png` / `-light.png` | 看板 | 1440 × 900 | 深 / 浅 | 四列；"待启动"为空列 |
| `sessions-board-560-dark.png` | 看板 | 560 × 900 | 深 | 列保持 232 的最小宽度，看板横向滚动 |
| `sessions-no-match-1440-light.png` | 列表 | 1440 × 900 | 浅 | 过滤后为空："没有符合条件的会话"与"清除筛选" |
| `sessions-menu-1440-dark.png` / `-light.png` | 列表 | 1440 × 900 | 深 / 浅 | 在第二行上右键：会话菜单在指针处，对象行保持悬停底色，行尾"…"显示 |
| `sessions-batch-{1440,560}-{dark,light}.png` | 列表，多选（A2-1b） | 1440 / 560 × 900 | 深 / 浅 | 像鼠标用户一样选了前三行（点第一行的框，`⇧`-点第三行的框）：批量条取代页顶栏，同高同位；三态框为半选、"已选 3 项"、固定 / 归档 / 取消选择；选中行着色。560：动作的字完整，取消选择收为图标 |
| `sessions-batch-notice-1440-{dark,light}.png` | 列表，归档后（A2-1b） | 1440 × 900 | 深 / 浅 | 焦点在第一行时 `⌘A` 选中全部 6 个，点"归档"：夹具里有 1 个会话标为本进程运行中，被跳过。归档 5 个后列表只剩它，"已归档"为 5；主区底部居中的提示条"已归档 5 项，跳过 1 项运行中的会话"与"撤销"；批量条退回页顶栏 |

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

生成：`cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/inspector-pin-screens.lab.ts`。环境与夹具同上；中文界面，Inspector 在"运行"分页。夹具里 A = "Provider settings refactor"（有一个子 Agent），B = "Provider settings in tasks"。真实 Core 上的同一流程（含命令在 A 的工作树里执行、重启后保留）见打包应用探针 `m2-a4`（[../ACCEPTANCE.md](../ACCEPTANCE.md) §6）。A2-6 之后重新生成（代码 `b339da1`）：标题区分页的间距随窗格收缩（`M2-L09`），子 Agent 树用共用的图标与词（`M2-L08`）。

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

## 会话页状态（A2-6）

生成：`cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/session-status-screens.lab.ts`。环境与夹具同上；生成时的代码 `b339da1`。"Provider settings in tasks"有 5 个执行任务（等待确认、失败、提议、运行中、运行结束），Inspector 在"运行"分页、滚到子 Agent 树；"Session tags migration"停在人工闸门。点开会话后行仍有焦点，所以侧栏选中行显示"…"（`M2-L11` 修复后时间不再从按钮旁露出）。真实 Core 上的标题与 Inspector 见打包应用探针 `m2-a6`（[../ACCEPTANCE.md](../ACCEPTANCE.md) §8）；执行任务与子会话需要模型提出委派，没有在打包应用里构造。

| 文件 | 宽 × 高 | 主题 | 状态 |
|---|---|---|---|
| `session-status-tasks-1440-{dark,light}.png` | 1440 × 900 | 深 / 浅 | 任务卡片按"需要你"在前：等待确认（手形图标、"等待确认"为闸门色）、失败（叉、`--bad`）在上，提议（空心圆）、运行中（活动环）、运行结束（中性）在下；Inspector 子 Agent 树同样的图标与词 |
| `session-status-tasks-1440-light-en.png` | 1440 × 900 | 浅 | 同上，英文："Waiting for approval""Failed""Active""Turn ended"；Inspector 五个分页标签完整，权限选择器"Workspace"完整、说明在后截断 |
| `session-status-tasks-560-dark.png` | 560 × 900 | 深 | 窄窗口，Inspector 不打开；卡片的标题换行，状态词保留 |
| `session-status-gate-1440-{dark,light}.png` | 1440 × 900 | 深 / 浅 | 标题下的状态标签：中性底色里的手形图标与"等待确认"（只有文字着色），其后"未结案"；闸门卡片的按钮"确认并继续"，与收件箱同词 |

## 时间线视图（A2-7）

生成：`cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/timeline-screens.lab.ts`。环境同上（Chromium，不是 WKWebView）；生成时的代码 `b97aebc`。夹具：运行中的"Provider settings refactor"有两次运行（第一次已结束，第二次进行中）、一个子 Agent `reviewer`、三个任务。**事件只带 Core 实际存下的字段**（标识、名称、步骤、状态、数字）；工具的参数与结果由夹具的对话记录（`visualToolTranscript`）经 `GetRuntimeEventDetails` 读出，与 Core 一致（DESIGN §14.4）。

| 文件 | 宽 × 高 | 主题 | 状态 |
|---|---|---|---|
| `timeline-1440-{dark,light}.png` | 1440 × 900 | 深 / 浅 | 三栏：Agent 与任务 · 事件 · 详情。选中失败的 `shell`（第 2 步）："42 秒 · 失败"，详情的事实、参数（`npm test -- provider`）与结果来自对话记录，"原始事件"折叠。组头"运行 · 09:02:00 · 已结束 · 6 分 2 秒"与"进行中"；最后一行 `shell` 第 4 步"进行中"带活动环 |
| `timeline-1024-{dark,light}.png` | 1024 × 900，侧栏收起 | 深 / 浅 | 两栏：事件 · 详情；Agent 树收进工具条左端的"build 运行中"菜单，类别收为"全部"下拉 |
| `timeline-768-{dark,light}.png` | 768 × 900 | 深 / 浅 | 一栏：选中行后详情覆盖事件列表，左上"返回" |
| `timeline-560-{dark,light}.png` | 560 × 900 | 深 / 浅 | 一栏的事件列表；页顶栏的视图分段只有图标 |
| `timeline-560-detail-{dark,light}.png` | 560 × 900 | 深 / 浅 | 同上，详情覆盖。标题栏里"新对话"只露出"话"：Tab 条在 560 宽横向滚动、活动 Tab 完整可见，前一个 Tab 在渐隐里（Module 1 `AC-T-10` 的设计行为，与 A2-1b 的 `sessions-batch-560-light.png` 相同） |
| `timeline-subagent-1440-dark.png` | 1440 × 900 | 深 | 选中 `reviewer`：事件列表换成它自己会话的事件（`read_file` 等） |
| `timeline-task-1440-light-en.png` | 1440 × 900 | 浅 | 英文；选中任务"Review the provider tests"：依赖、执行者（链接到 `reviewer`）、租约持有者与到期；就绪前"Start worker"不可用，"Cancel worker"可用 |

## Notebook 视图（A2-8）

生成：`cd frontend && npx playwright test -c <本工作树开发服务的配置> visual-tests/notebook-view.spec.ts`。Chromium，不是 WKWebView；夹具 `?notebook=on`（桩默认执行关闭）。夹具 Notebook（`visual/fixture-data.ts`）："Markdown、代码、代码、代码"，三个代码格执行序 1、2、3，第三格（`py-2`）有 64 × 64 的图片输出，最后一格是错误。WKWebView 里真实 Core 的同一视图见 [../../verification/runs/](../../verification/runs/) `2026-11-28T11-08-36Z-m2-a8` 的两张快照。

| 文件 | 宽 × 高 | 主题 | 状态 |
|---|---|---|---|
| `notebook-view-1440-{dark,light}.png` | 1440 × 900 | 深 / 浅 | 页顶栏第四段"Notebook"选中；工具条、两种语言的内核行；单元格序号 1–4 是位置，代码格的执行序在状态后单列 `[1]`–`[3]`；图片按自身尺寸。资源检查在页面下方，不在画面内（受控进程的样式见 WKWebView 快照 `06`） |
| `notebook-view-560-dark.png` | 560 × 900 | 深 | 页顶栏分段只有图标；单元格头的元数据收起（`.is-compact`） |
