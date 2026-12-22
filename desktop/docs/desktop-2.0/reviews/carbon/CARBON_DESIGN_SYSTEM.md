# Lumen Precision Glass 2.0 视觉设计系统（Carbon Review）

> **设计定位**：现代原生桌面级极简冷光精度系统（**Lumen Precision Glass 2.0**）。延续现有 `tokens.css` 冷静深海/冰灰空间基底与无霓虹克制原则，修正 `R2` 过胖圆角导致的同心度失衡与规范漂移，补充写租约/认知语义色、紧凑密度挡位与完整空间阴影矩阵。

---

## 1. 现状诊断与视觉修正方向

对比当前 `wt/desktop-2.0-workbench/frontend/src/styles/tokens.css`（`74b6c44`）与 `docs/design-system.md`：
1. **应当承接的资产**：深蓝黑玻璃基底（`#0b111c` / `#eef2f8`）、四阶对比度检验通过的前景色板（`--fg` 至 `--fg-4`）、单一冷蓝强调色（`--accent`）、顶边 `1px` 高光折射线（`--edge-highlight`）、系统级 SF Pro + PingFang SC + SF Mono 字体栈。
2. **必须修正的四处问题**：
   - **`R2` 圆角膨胀导致同心失序**：`0afe945` 将 `--r-md` 拉到 `10px`、`--r-lg` 拉到 `14px`、`--r-xl` 拉到 `18px`，甚至出现了文档漂移（`design-system.md:69` 写 `--r-lg: 14`，而 `:81` 的 `--r-card` 仍写 `10`）。在卡片套小行、弹出层套菜单项时极易出现“内角比外角还圆”或空间松垮的问题。
   - **`52px` 标题栏过厚**：`mac-inset` 顶栏 `52px` 中 Tab 仅占 `28px`，上下留白过多。Carbon 校准至 **`42px`**，紧凑而不压迫。
   - **缺失双密度挡位（Density Mode）**：Agents 阅读适合疏朗（`Comfortable`），IDE 文件树/变量调试/All Sessions 表格需要高密度（`Compact`）。
   - **缺失 LC 核心差异化语义色**：需要独立且柔和的 **青蓝租约色（`--lease`）** 与 **紫靛认知/实证色（`--evidence`）**，区分普通提示蓝（`--accent`）与警告黄（`--warn`）。

---

## 2. 色彩系统（Dark & Light 完整数值与对比度）

### 2.1 背景与四层空间材质栈（Material Stack）
桌面应用的立体感不靠厚重阴影和刺眼渐变，而靠**清晰、克制的亮度阶梯（Ground → Sheet → Card → Float）**：

| Token | 用途 | Dark (`data-theme="dark"`) | Light (`data-theme="light"`) |
|---|---|---|---|
| `--bg-window` | 窗口原生底色（Title Deck / Rail / Sidebar / Status） | `#0b111c` | `#eef2f8` |
| `--bg-ground` | 顶中柔光建筑级微渐变底面 | `radial-gradient(1100px 480px at 38% -10%, rgba(54,118,232,0.16), transparent 70%), linear-gradient(180deg, #0d1422 0%, #090e17 100%)` | `radial-gradient(1100px 480px at 38% -10%, rgba(96,156,255,0.14), transparent 70%), linear-gradient(180deg, #f3f6fb 0%, #e9eef6 100%)` |
| `--surface-content` | 主区 Sheet、Inspector Sheet、底栏 Sheet | `rgba(21, 30, 46, 0.78)` | `rgba(255, 255, 255, 0.84)` |
| `--surface-content-solid` | 实底控件、活动 Tab、代码编辑器基底 | `#141d2e` | `#ffffff` |
| `--surface-sunken` | 下沉槽（分段控件底槽、代码/Diff 块、导航槽） | `rgba(0, 0, 0, 0.24)` | `rgba(20, 40, 80, 0.045)` |
| `--surface-card` | 内嵌卡片（WorkUnit、ApprovalCard、Check） | `rgba(255, 255, 255, 0.035)` | `rgba(246, 249, 253, 0.88)` |
| `--surface-card-hover` | 卡片悬停态 | `rgba(255, 255, 255, 0.058)` | `rgba(240, 245, 252, 0.98)` |
| `--surface-control` | 按钮、输入框、静态胶囊 | `rgba(255, 255, 255, 0.06)` | `rgba(20, 40, 80, 0.05)` |
| `--surface-control-hover` | 控件悬停态 | `rgba(255, 255, 255, 0.10)` | `rgba(20, 40, 80, 0.085)` |
| `--surface-float` | 弹出菜单、Composer 浮岛、Hover 文档卡 | `rgba(26, 36, 55, 0.90)`（`backdrop-filter: blur(24px) saturate(140%)`） | `rgba(255, 255, 255, 0.94)`（`backdrop-filter: blur(24px) saturate(140%)`） |
| `--surface-float-solid` | 抽屉（Drawer）、Toast、Modal（无模糊开销） | `#182235` | `#ffffff` |
| `--surface-scrim` | 模态与抽屉遮罩层 | `rgba(4, 8, 16, 0.52)` | `rgba(24, 34, 54, 0.22)` |

### 2.2 文本前景色与状态交互色（WCAG AA 达标）

| Token | 语义与约束 | Dark Hex | Dark 实测最低对比度 | Light Hex | Light 实测最低对比度 |
|---|---|---|---|---|---|
| `--fg` | 主标题、正文、活动 Tab 文字 | `#e9eef7` | `13.8 : 1` | `#17202e` | `14.2 : 1` |
| `--fg-2` | 次级文本、非活动可读标题 | `#b6c0d1` | `8.4 : 1` | `#3f4b5e` | `7.6 : 1` |
| `--fg-3` | 辅助元数据、最浅可读文本（硬保底 `≥4.5:1`） | `#98a4b9` | `5.2 : 1` | `#505b72` | `5.4 : 1` |
| `--fg-4` | **仅限非文本元素**（分隔符、禁用图标、折叠箭头 `≥3.0:1`） | `#6f7b94` | `3.3 : 1` | `#7a8597` | `3.2 : 1` |
| `--state-hover` | 列表行 / 菜单项 / 非活动 Tab 悬停 | `rgba(148, 186, 255, 0.07)` | — | `rgba(30, 80, 170, 0.055)` | — |
| `--state-selected` | 选中行、活动 Rail 按钮底色 | `rgba(84, 150, 255, 0.16)` | — | `rgba(36, 110, 230, 0.11)` | — |
| `--state-selected-strong` | 文本选区、强选中强调 | `rgba(84, 150, 255, 0.24)` | — | `rgba(36, 110, 230, 0.18)` | — |

### 2.3 核心品牌色与扩展六维语义色

| 语义角色 | 主色 (`Dark` / `Light`) | 柔底 (`-soft`) | 描边 (`-line`) | 专属用途 |
|---|---|---|---|---|
| **Accent（主交互蓝）** | `#4d97ff` / `#2370e6` | `rgba(77,151,255,0.14)` / `rgba(35,112,230,0.10)` | `rgba(102,168,255,0.36)` / `rgba(35,112,230,0.30)` | 主按钮、焦点环（`rgba(102,168,255,0.70)`）、活动条标 |
| **OK（校验通过/绿）** | `#4fd1a1` / `#0a7050` | `rgba(79,209,161,0.13)` / `rgba(17,148,106,0.10)` | `rgba(79,209,161,0.32)` / `rgba(17,148,106,0.30)` | `VerifyDelivery` 通过、测试通过、新增代码行 |
| **Warn（闸门/注意/琥珀）** | `#f2bd5c` / `#8a4f00` | `rgba(242,189,92,0.13)` / `rgba(214,140,20,0.12)` | `rgba(242,189,92,0.32)` / `rgba(178,107,0,0.30)` | Workflow Gate、待审批徽标（`--on-warn: #1d1300` / `#fff`）、DAP 断点命中行 |
| **Bad（错误/删除/珊瑚红）** | `#ff7a7a` / `#b02a2a` | `rgba(255,122,122,0.13)` / `rgba(210,60,60,0.09)` | `rgba(255,122,122,0.32)` / `rgba(210,60,60,0.28)` | 失败退出、致命报错、删除代码块、高危动作 |
| **Lease（新增：写租约青）** | `#38bdf8` / `#0284c7` | `rgba(56,189,248,0.13)` / `rgba(2,132,199,0.10)` | `rgba(56,189,248,0.34)` / `rgba(2,132,199,0.28)` | **Carbon 新增**：`WriteLease` 文件锁槽边线、树锁徽标、Worktree 系留药丸 |
| **Evidence（新增：认知实证靛）** | `#a78bfa` / `#6d28d9` | `rgba(167,139,250,0.13)` / `rgba(109,40,217,0.09)` | `rgba(167,139,250,0.32)` / `rgba(109,40,217,0.26)` | **Carbon 新增**：认知图谱断言节点、经验匹配标记、Context 投影引用片段 |

- **图谱与分支泳道色（`--c1..--c6`）**：Dark `#5aa2ff`, `#4fd1a1`, `#b493ff`, `#f2bd5c`, `#5fd0e6`, `#ff8fb1`；Light `#2370e6`, `#11946a`, `#7c4fe0`, `#c27a00`, `#0f8fb0`, `#d1477a`。

---

## 3. 排版与字阶系统（Typography）

- **字体族**：
  - `--font-ui`: `-apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Hiragino Sans GB", "Helvetica Neue", sans-serif`
  - `--font-display`: `-apple-system, BlinkMacSystemFont, "SF Pro Display", "PingFang SC", "Helvetica Neue", sans-serif`
  - `--font-mono`: `ui-monospace, "SF Mono", "JetBrains Mono", Menlo, Consolas, monospace`
- **字阶数值表**：

| Token | px | Line Height | Weight | 场景 |
|---|---|---|---|---|
| `--text-display` | `22px` | `1.30` | `600` | Agents Home / Welcome 主引导标题（注意：从 24px 收敛至 22px 防止中文显蠢笨；**严禁负字间距**） |
| `--text-xl` | `18px` | `1.35` | `600` | 设置大标题、会话全屏标题 |
| `--text-lg` | `15px` | `1.40` | `600` | 区块标题（`h3`） |
| `--text-md` | `14px` | `1.45` | `500` | Composer 输入文本、Dialog 标题 |
| `--text-sm` | `13px` (Compact `12px`) | `1.45` | `400/500` | 常规正文、Tab 标题、列表主标题、表单项 |
| `--text-xs` | `12px` (Compact `11.5px`) | `1.42` | `400/500` | 次级按钮、Inspector 描述、辅助说明 |
| `--text-2xs` | `11px` | `1.36` | `400/500` | 状态栏文字、列表副行时间戳、Shortcut 键帽（强制 `font-variant-numeric: tabular-nums`） |
| `--text-3xs` | `10px` | `1.20` | `700` | 仅限计数徽标（如 `9+`）与 `SCOPE` 微标签 |
| `--mono-code` | `12.5px` | `1.55` | `400` | CodeMirror 6 代码编辑器与 Diff 查看器正文（支持用户在 Settings `11–16px` 调节） |

---

## 4. 同心圆角校准与 4px 栅格间距（Concentric Radii & Spacing）

### 4.1 间距基数（4px Grid）
`--sp-1: 4px`, `--sp-2: 8px`, `--sp-3: 12px`, `--sp-4: 16px`, `--sp-5: 20px`, `--sp-6: 24px`, `--sp-8: 32px`。

### 4.2 精确同心圆角定律（修正 `R2` 过圆失控）
> **同心公式**：当内层控件嵌入外层容器、间距为 $d$ 时，必须满足 $R_{\text{inner}} = \max(4\text{px}, R_{\text{outer}} - d)$，绝不允许内圆大于外圆减去内边距。

| Token | Carbon 校准值 | 取代 `74b6c44` 旧值 | 适用组件与同心几何校验 |
|---|---|---|---|
| `--r-2xs` | **`4px`** | (新增) | `.kbd` 键帽、`3xs` 作用域徽标、行内代码块 |
| `--r-xs` | **`6px`** | `6px` | Tab 内 `×` 热区、树列表行（在 `4px` 内边距的侧栏中）、菜单项（嵌套在 `12px` 浮层 + `6px` padding 内：$12 - 6 = 6\text{px}$ **完美同心！**） |
| `--r-sm` | **`7px`** | `8px` | 紧凑按钮（`.btn-sm`）、输入框、Chip、分段控件内部滑块 |
| `--r-tab` | **`8px`** | `10px` (`--r-md`) | **Title Deck 精雕 Tabs**（嵌套在 `42px` 顶栏上下留 `7px`，`8px` 圆角干脆利落） |
| `--r-md` | **`10px`** | `10px / 14px` | 标准按钮、侧栏会话行（`padding: 6px 8px`）、内容区卡片（`WorkGroup`、`ApprovalCard`、`CheckCard`，彻底统一 `design-system.md` 的 `--r-card: 10px`！） |
| `--r-lg` | **`12px`** | `14px` | 弹出菜单（Popover）、Dropdown、ContextMenu、Toast（内部 `padding: 6px`，内菜单项圆角 `6px`，严格 $12 - 6 = 6$） |
| `--r-pane` | **`14px`** | `16px` | Main Sheet、Inspector Sheet、Bottom Dock Sheet、Composer 浮岛（嵌套在 `--pane-gap: 6px` 窗口底面上，棱角挺拔不显钝） |
| `--r-sheet` | **`18px`** | `20px` | Modal 对话框、Welcome Settings Sheet |
| `--r-pill` | **`999px`** | `999px` | **仅限**：状态开关（Switch）、计数徽标、Worktree 胶囊、圆形发送按钮——**禁止用于主导航 Tab 与大按钮** |

---

## 5. 边框、阴影与高对比度规范

1. **Retina 0.5px 描边规范**：所有盒状边框优先使用 `box-shadow: inset 0 0 0 0.5px var(--line)`（高亮/激活为 `var(--line-strong)`），避免 1x 普通屏与 2x Retina 屏下 CSS `1px border` 粗细不一；仅在区块横/竖分割线上使用 `border-bottom: 1px solid var(--line)`。
2. **顶边高光折射**：每个 `.sheet` 顶沿保留 `1px` 渐隐微光（`linear-gradient(90deg, transparent, var(--edge-highlight) 20%, var(--edge-highlight) 80%, transparent)`），强化玻璃切面质感而不靠任何发光边框。
3. **四阶阴影表（Dark / Light）**：
   - `--shadow-control`: Dark `0 0.5px 0 rgba(255,255,255,0.06) inset, 0 1px 2px rgba(0,0,0,0.24)` / Light `0 0 0 0.5px rgba(20,40,80,0.10), 0 1px 2px rgba(20,40,80,0.06)`
   - `--shadow-pane`: Dark `0 0 0 0.5px rgba(160,190,240,0.10), 0 1px 2px rgba(0,0,0,0.20), 0 8px 24px -12px rgba(0,0,0,0.45)` / Light `0 0 0 0.5px rgba(20,40,80,0.08), 0 8px 24px -14px rgba(20,40,80,0.16)`
   - `--shadow-float`: Dark `0 0 0 0.5px rgba(170,200,255,0.14), 0 12px 32px -8px rgba(0,0,0,0.58)` / Light `0 0 0 0.5px rgba(20,40,80,0.10), 0 12px 30px -10px rgba(20,40,80,0.22)`
   - `--shadow-sheet`: Dark `0 0 0 0.5px rgba(170,200,255,0.15), 0 24px 64px -16px rgba(0,0,0,0.68)` / Light `0 0 0 0.5px rgba(20,40,80,0.12), 0 24px 60px -18px rgba(20,40,80,0.32)`
4. **`prefers-contrast: more`（macOS 高对比度无障碍）**：透明表面强制替换为 `--surface-content-solid` / `--surface-float-solid`，描边升格为 `1px solid var(--line-strong)`，活动 Tab 加注 `--accent` 内边框。

---

## 6. 组件密度（Density）与图标（Iconography）规范

### 6.1 双密度模式（Settings > 通用与外观 可切换）
| Token | `comfortable`（默认，Agents 友好） | `compact`（高密度工程，IDE 友好） |
|---|---|---|
| `--ctl-md`（标准控件/输入框） | `30px` | `26px` |
| `--ctl-sm`（紧凑按钮/分段控件） | `26px` | `22px` |
| `--ctl-xs`（胶囊/关闭热区） | `22px` | `18px` |
| `--tree-row-h`（Explorer/Search 行高） | `26px` | `22px` |
| `--table-row-h`（All Sessions/Checks 行高） | `44px` | `34px` |
| `--pane-gap`（区块外边距） | `6px` | `4px` |

### 6.2 Lucide React 图标标准
- 唯一图标库：**`lucide-react`**（严禁自绘第二套图标、严禁 Emoji 作为功能按钮、严禁 Unicode 符号充当按钮）。
- 精确尺寸阶梯：`18px`（`Activity Rail` 主导轨，统一 `strokeWidth={1.75}`）、`15px`（Title Deck 工具钮、Settings 导航）、`14px`（Tab 图标、Toolbar 按钮、PageBar 动作）、`13px`（行内文件树图标、Tree Chevron、Worktree 小标）、`12px`（关闭 `×`、Pin 钉、`kbd` 辅助图标）。

---

## 7. Shell 栅格基准（Layout Grid）

- **参考视口**：`1440 × 900`（最低 `560 × 540`）。
- **固定外框轨距**：`--toolbar-h: 42px`（macOS inset 红绿灯留白 `76px`）；`--rail-w: 48px`；`--statusbar-h: 24px`；`--pane-gap: 6px`。
- **弹性工作区**：`--sidebar-w: 260px`（`200–420px`）；`--main-min: 460px`（伴随分屏单侧 `380px`）；`--inspector-w: 328px`（`280–520px`）；`--bottom-h: 240px`（`140px ~ calc(100% - 180px)`）；`--reading-w: 760px`。
