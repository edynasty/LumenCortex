# LumenCortex Desktop 2.0 高级动效系统规格（Carbon Review）

> **动效哲学**：**外壳不动，内容呼吸；即刻交互，零延迟感知；高频遥测零动画。**  
> 本规格兼容并精准微调 `docs/motion-design.md` 与 `tokens.css`，为全部 **13 类核心交互场景**提供逐项可验收参数与 WKWebView 帧率工程约束。

---

## 1. 动效基础 Token 表（Time & Curve）

| Token | 校准时长 | 适用层级 | 与 `74b6c44` 对比说明 |
|---|---|---|---|
| `--dur-instant` | **`70ms`** | 按钮按压缩放、断点点亮、拖拽插线出现 | 比原 `80ms` 更干脆，接近物理微动开关手感 |
| `--dur-fast` | **`110ms`** | Hover 变色、Tab 激活底色切换、待办消除淡出、浮层退出 | 保持毫秒级响应，不拖泥带水 |
| `--dur-base` | **`150ms`** | Tab 首次内容切入、Popover 弹出、Toast 进入、侧栏视图替换 | 核心微过渡黄金时长 |
| `--dur-panel` | **`190ms`** | Sidebar / Inspector / Bottom Dock 展开与折叠、左右 Drawer 滑入 | 严格封顶 `<200ms`，消除大面积位移疲倦 |
| `--dur-page` | **`210ms`** | Agents ↔ IDE 双透镜交叉切换、设置搜索命中定位高亮淡出 | **全局硬上限 `210ms`**，绝不使用 `280ms+` 慢动作 |

- **三条标准物理曲线**：
  - `--ease-out`: `cubic-bezier(0.16, 1, 0.3, 1)`（指数型快速起手、丝滑落地——用于进入与展开）
  - `--ease-standard`: `cubic-bezier(0.2, 0, 0, 1)`（冷静稳重——用于状态色与尺寸转换）
  - `--ease-in`: `cubic-bezier(0.4, 0, 1, 1)`（干脆利落收尾——用于极少数的退出淡出）

---

## 2. 13 项核心场景完整动效矩阵（9 要素全定义）

| # | 场景 | Trigger（触发源） | Initial State（初态） | Final State（终态） | Duration | Easing | Transform | Opacity | Layout Impact（布局影响） | Reduced Motion Behavior（减少动态效果） |
|---|---|---|---|---|---|---|---|---|---|---|
| **1** | **Mode Transition（双透镜切换）** | 点击 `Agents｜IDE` 或按 `⌘E` | 旧透镜主区/侧栏内容可见；切换控件胶囊位于旧项 | 42px Title Deck / 48px Rail / 24px Status Strip 纹丝不动；新透镜内容就位且目标焦点即刻可用 | `150ms`（滑块 `110ms`，侧栏宽差异过渡 `190ms`） | `--ease-out` | **无位移、无左右滑动**（两透镜非左右空间相邻关系） | 新内容 `0 → 1`（旧内容直接卸载或隐藏，不做交叉滞留） | 仅当两透镜保存的 Sidebar 宽度不同时触发 `--sidebar-current` 平滑变宽；否则零重排 | 即时替换内容与焦点，时长压至 `1ms` |
| **2** | **Tab Transition（标签新建/切换/关闭）** | 点击 Tab、`⌘T`、`⌘W`、MRU `⌃Tab` | 新建：尚未存在；切换：另一 Tab 激活；关闭：指针停在 `×` 上 | 新建就位并激活；切换底色切到新 Tab；关闭后相邻 Tab 填充空位（延迟至指针离开重排） | 新建 `110ms`；激活 `110ms`；**关闭 `0ms`**（立即移除） | `--ease-out` / `--ease-standard` | **无水平缩放挤压**；新建 Tab 无 `width: 0→auto` 拉伸 | 新建 Tab `0 → 1`；首次挂载的面板内容 `0 → 1`（已缓存 Tab 切回 **`0ms` 无淡入防止频繁切 Tab 闪烁**） | 关闭 Tab 时指针若仍在 `.tabstrip-list` 内，其余 Tab 宽度暂时锁死（Safari 模式），`onPointerLeave` 时一次性无动画重排 | 全部 `1ms` 直切，不保留延迟重排以外的视觉渐变 |
| **3** | **Sidebar Expand/Collapse（侧栏开合）** | `⌘B`、点击当前活动栏图标、拖过折叠阈值 | 停靠：`--sidebar-current: var(--sidebar-w)`；窄屏 Drawer：`translateX(-12px), opacity: 0` | 停靠：`0px`（内容 `opacity: 0`）；Drawer：`translateX(0), opacity: 1` | 停靠 `190ms`；Drawer 进 `190ms` / 出 `110ms` | 停靠 `--ease-standard`；Drawer 进 `--ease-out` / 出 `--ease-in` | 停靠：无（仅 CSS `@property --sidebar-current` 长度变化）；Drawer：`translateX(-12px → 0)` | 停靠内部 `.sidebar-frame` `1 → 0`；Drawer `0 → 1` | **可控重排**：动画期间主区 CodeMirror/xterm 暂停逐帧 resize，`transitionend` 时一次性通知重算；拖动期间加 `.is-resizing` 关掉过渡 | 即时切换宽度/显隐，无位移，时长 `1ms` |
| **4** | **Panel Transition（Inspector 与底栏）** | `⌘I`（右侧栏）、`⌃\``（底部面板） | 停靠闭合态尺寸为 `0px`；或从最大化还原 | 停靠展开至各自记住高度/宽度；最大化切换直接到位 | 展开/收起 `190ms`；**最大化 `0ms`** | `--ease-standard` | Drawer 态右栏 `translateX(12px → 0)`；底栏无 transform | 右栏内部 `0 → 1`（`110ms`） | 底栏过渡期间锁定 `xterm.fit()`，结束后一次性调用 `fitAddon.fit()` 防滚动跳动 | 即时开合，时长 `1ms` |
| **5** | **Dropdown（下拉与右键菜单）** | 点击 Select / Project / `All Tabs ▾` 或右键菜单 | 挂载于 Anchor 附近，`scale(0.97)`，`translateY(±3px)`，`opacity: 0` | 自然展开至目标尺寸与锚点原位 | 进入 `140ms`；**关闭 `0ms`**（原生菜单立即消失，绝不做拖尾关闭动画） | `--ease-out` | `translateY(-3px) scale(0.97) → none`（向上弹出则为 `+3px`） | `0 → 1` | **零影响**（独立 `z-popover` 绝对定位脱离文档流） | 无缩放和位移，直接显示/关闭 |
| **6** | **Modal（模态窗与欢迎 Sheet）** | 打开 Welcome Settings Sheet / 切换项目确认框 | Scrim `opacity: 0`；Dialog `scale(0.98) translateY(6px), opacity: 0` | Scrim 渐暗至 `--surface-scrim`；Dialog 居中落稳 | 进入 `160ms`；退出 `110ms` | 进 `--ease-out`；出 `--ease-in` | `scale(0.98) translateY(6px) → none` | `0 → 1`（退：`1 → 0`） | **零影响**（`z-modal` 覆盖层，挂载焦点陷阱） | 去除 `scale/translate`，仅 `1ms` 显隐 |
| **7** | **Toast（轻提示条）** | 保存失败、错误告警、复制成功、过期拒绝提示 | 位于主面板下缘或右上角，`translateY(8px), opacity: 0` | 落至距底 `16px` 安全位置并保持 `4s`（错误类常驻直至手动关闭） | 进入 `150ms`；退出 `110ms` | 进 `--ease-out`；出 `--ease-in` | `translateY(8px) → 0`（退出 `0 → 4px`） | `0 → 1`（退：`1 → 0`） | **零影响**（`z-toast` 悬浮，受 `--main-start / --main-end` 约束居中于主区） | 无滑动，直接原地出现与消失 |
| **8** | **Agent Running（运行中呼吸与微指示）** | `Session.status === "running"` | 静态图标 / 待命点 | 复用 `.lumen-indicator`（`a1-turn` 极低对比旋转微光弧 `14px`）+ Tab 图标位温和呼吸（绝不用大面积高饱和霓虹脉冲） | 持续周期 `2200ms`（仅限纯装饰矢量微弧，非交互过渡） | `linear`（旋转）/ `ease-in-out`（呼吸 `0.65 ↔ 1.0`） | 仅微弧 `rotate(0 → 360deg)` | 微弱 `0.65 ↔ 1.0` | **零影响**（独立合成层 `transform/opacity`，`will-change` 按需启用） | **完全静止**！转为静态亮蓝色运行图标 + 明确“运行中”文字与读屏标签 |
| **9** | **Task Status（分诊行与看板状态跃迁）** | Core `task_states` 更新 / `Attention` 状态消除 | 原状态行在“需要关注”列表；或新待审批项到达 | **新到达**：轻柔滑入；**已处理消除**：行自身淡出移除；**看板换列**：新列**直接出现**（绝不做跨列飞卡片重排！） | 到达 `150ms`；消除 `110ms`；看板换列 **`0ms`** | `--ease-out` / `--ease-in` | 仅新到达 `translateY(4px) → 0`；其它无位移 | 到达 `0 → 1`；消除 `1 → 0` | 消除结束后下方行直接补位（禁止昂贵的 FLIP 列表滑位动画，防止高频事件抖屏） | 直接呈现最新状态与位置 |
| **10** | **Tool Invocation（工具作业组与详情抽屉）** | Agent 发起工具调用或用户点击展开 WorkGroup | 作业组折叠态单行（`34px`） | 展开显示工具调用清单，或新工具行插入正在执行的 WorkGroup 尾部 | **行内高频追加 `0ms`**；手动点击展开/折叠容器使用瞬时切换（箭头旋转 `110ms`） | `--ease-standard` | 展开箭头 `rotate(0deg → 90deg)` | 展开内容 `0 → 1` (`110ms`) | 子项直接呈现避免长对话流滚动位置跳锚（保持 Scroll Anchoring 稳定） | 箭头直接切换方向，内容即刻呈现 |
| **11** | **Diff Update（工作树修订与代码差分增量）** | Core 发出 `edit.committed` 或用户点击下一文件 | 旧代码修订或未高亮块 | 新增变更行给予一次性极浅高光闪烁（`--diff-add-mark` 淡回 `--diff-add-bg`）；正在巡检中的当前 Hunk 平滑跳转 | 增量提示闪烁 `210ms`；代码行更新 **`0ms`** | `--ease-standard` | 无 | 背景色由亮高光回落常驻底色 | **零重排**（仅背景颜色变化） | 无颜色闪烁，直接呈现最终 Diff 底色 |
| **12** | **Search（全局代码检索与快速打开）** | 键入搜索词（`150ms` 防抖后触发） | 空白或上一批结果 | 结果列表直接替换更新（无淡入无交错延迟，确保键盘连按 `F4` 零等待）；编辑器跳转后目标行闪现 `1.5s` 高亮提示 | 结果替换 **`0ms`**；编辑器跳转行高亮淡出 `210ms`（1.2s 停留后淡出） | `--ease-standard` | 无 | 仅目标行背景高亮淡出 | **零重排**（虚拟列表固定行高 `22px`） | 目标行直接静态高亮 `1.5s` 后移除 |
| **13** | **Settings Navigation（设置面板切换与搜索高亮）** | 点击左侧 6 域导航或点击搜索结果跳转到具体控件 | 当前面板可见或处于另一面板 | **左侧导航切换**：旧面板隐藏，新面板主体 `opacity: 0 → 1`；**搜索跳转**：目标控件行获得柔和蓝底高亮并淡出 | 导航切换 `110ms`；搜索命中高亮淡出 `210ms`（保持 1s 后淡出） | `--ease-out` | **无上下/左右平移**（导航面板间无强方向拓扑） | 主体 `0 → 1` | 零影响（顶部 `settings-head` 固定不动） | 导航切换 `1ms`；搜索命中静态底色维持 `1.5s` 后移除 |

---

## 3. WKWebView 性能与合成层工程纪律

1. **只动画 GPU 合成属性**：13 项场景中，除 **停靠侧栏 / 右栏 / 底栏的 3 处容器尺寸变化**（经 `@property --sidebar-current` 严格收口在单条 CSS 变量过渡，拖动分隔条时通过 `.is-resizing` 瞬间关闭）外，**其余全部只动 `opacity`、`transform` 与颜色**。
2. **绝不在动画帧读取 DOM 几何**：禁止在 `requestAnimationFrame` 中循环调用 `getBoundingClientRect()` 或 `scrollWidth`。
3. **重型组件防重排护盾（CodeMirror + xterm）**：
   - 在 `sidebar`、`inspector` 或 `bottom-dock` 开始 `190ms` 展开/收起过渡时，向 `AppShell` 添加状态位或延迟 `ResizeObserver` 回调：动画过程中保持内部编辑视口和终端 Canvas 冻结，仅在 `transitionend` 时触发**唯一一次** `editor.requestMeasure()` 与 `fitAddon.fit()`。
   - **实测帧预算指标**：在打包后的 `LumenCortex Desktop.app`（macOS WKWebView）内运行任意上述过渡时，帧间隔 P95 必须 **`≤ 16.7ms`**（60fps 满帧，最高硬红线 `20ms`）。
4. **可访问性底线**：`tokens.css` 的 `@media (prefers-reduced-motion: reduce)` 强制将全局 `--dur-*` 压至 `1ms`，同时**绝对禁止仅用动画传递信息**（运行态必须搭配文字和图标、告警必须伴随数字角标和无障碍 `aria-live="polite"` 播报）。
