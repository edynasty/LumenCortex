# Settings 系统全面重构设计（Carbon Review）

> **设计目标**：终结“多处入口割裂”、“靠隐藏 DOM 偷留未保存数据”、“配置与日用视图混在左侧活动栏”、“找不到某个设置项到底在全局还是项目里生效”四大痛点，同时严格守住仓库铁律：**不把无关概念揉成一团大杂烩，保留每个配置域独立的校验与保存语义**。

---

## 1. 对现有 `S2` 实现（`SettingsView.tsx`）的深度审视

当前 `wt/desktop-2.0-workbench`（`74b6c44`）已经完成了“打开项目时 Settings 作为 Tab、欢迎页保持 Sheet”的双宿主架构，这是一个很好的基础。但它还存在**四处必须改进的结构欠缺**：

1. **隐式 DOM 留存不可靠且不可见**：`SettingsView.tsx:127` 依靠首次打开后 `hidden` 保持挂载来“保住未保存的 Provider 编辑”。这导致：关闭设置 Tab 后界面没有任何“你有未保存设置草稿”的提示（Tab 上没有未保存圆点）；一旦切换面板再回来，用户不知道哪些改了、哪些已自动保存。
2. **没有设置搜索与索引**：现有 9 项导航里（通用、模型、权限、MCP、技能、插件、工作区信任、快捷键、关于）缺乏搜索框。加上即将迁入的 `Agents 目录`、`编辑器`、`终端`、`认知`、`调试授权`，用户靠肉眼翻找的成本会急剧上升。
3. **`AgentsPage`（智能体配置）仍留在左侧主活动栏**：日常开发并不需要每小时去修改 Agent Prompt 和并发上限。把 `Agents 目录与模型策略` 合并入 Settings 的“模型与智能体”域，能为日常主导航省出宝贵空间。
4. **作用域与 Trust 关联不够显式**：虽然 `ProviderSettingsPanel` 区分了全局/项目目录，但整体设置系统缺少清晰的 **4 层作用域可视化徽标**，用户常困惑“改这个只影响本次会话、当前项目，还是所有仓库？”。

---

## 2. 六大配置域信息架构（6-Domain IA）

> **“一个导航外壳，独立保存语义”**：六个大域只负责清晰组织导航和搜索；域内具体模块（`Providers`、`MCP`、`Permissions`、`Skills`、`Plugins`）依然保持自己独立的表单校验、测试连通性与事务保存机制。

| 分类域 | 下属子面板（Pane） | 核心内容 | 对应 Core / 本地来源 |
|---|---|---|---|
| **1. 通用与外观** | `通用 (General)`<br>`通知与收件箱 (Notifications)` | 界面主题（系统/浅/深）、语言（中文/英文）、密度（舒适/紧凑）、状态栏显示选项、原生系统通知开关与静音类型 | 本机偏好 (`localStorage`) |
| **2. 模型与智能体** | `模型与 Provider (Models)`<br>`智能体目录与并发 (Agents & Concurrency)` | 全局/项目 Provider 目录（`{env:VAR}` 引用）、候选故障转移链、默认模型；原 `AgentsPage`（内置/自定义 Agent 预设、最大并发数、子 Agent 上限、Effective Prompt 预览） | 全局/项目 `lumencortex.json` + Core `Agents` |
| **3. 工作区与编辑器** | `编辑器与代码视图 (Editor)`<br>`终端与环境 (Terminal)` | 编辑器字体/字号/TabWidth/行号/Preview Tab 开关；默认终端 Shell、字号、回滚行数、恢复透镜默认布局 | 本机偏好 + 项目 `lumencortex.json` |
| **4. 工具、安全与审批** | `工具权限 (Permissions)`<br>`工作区信任 (Workspace Trust)`<br>`MCP 服务 (MCP)`<br>`技能与插件 (Skills & Plugins)` | 策略档位天花板、工具黑名单、将来的命令审批规则；`ADR-0013` 项目信任开关；MCP Server 连接状态与重连；Skill 目录与 Core 插件启用/导轨固定 | 全局/项目配置 + Core `trustedWorkspaces` + MCP/Plugins API |
| **5. 认知与验证** | `记忆与图谱策略 (Cognitive)`<br>`交付验证与检查 (Checks & Delivery)` | 认知记忆维护触发、经验提取确认策略、自动验证 Check 列表配置（受项目信任保护）、DAP 调试授权默认值（`SetDebugGrant`） | Core `Cognitive` + `Checks` + `DebugGrant` |
| **6. 快捷键与诊断** | `快捷键 (Keyboard Shortcuts)`<br>`存储与诊断导出 (Diagnostics)`<br>`关于 (About)` | 完整只读（2.1 可编辑）键位清单（支持按分类/冲突筛选）；Core 事件健康统计、一键打包脱敏诊断报告；桌面/Core 版本、自检摘要 | `DEFAULT_KEYBINDINGS` + Core `Health` / `DiagnosticStats` |

---

## 3. 四级作用域与覆盖关系模型（Scope Hierarchy）

Carbon 明确以 **四级精确作用域** 标注每一项配置（并在 UI 右侧显示统一 `10px` Scope Pill）：

```mermaid
flowchart LR
  S1["[本机 App] 浏览器/窗口外观与布局偏好 (不跨机)"] --> S2["[全局 Global] UserConfigDir/lumencortex.json (默认模型/Provider/全局并发/Trust列表)"]
  S2 --> S3["[项目 Project] repo/lumencortex.json (受 ADR-0013 Workspace Trust 保护 · 项目Check与覆盖)"]
  S3 --> S4["[会话 Session] 单对话临时覆盖 (当前 ModelRef / Effort / Policy上限 · 不改配置文件)"]
```

**透明覆盖提示规则**：
- 若某配置同时存在 `[全局]` 与 `[项目]` 覆盖（例如全局默认模型为 `deepseek/chat`，但当前项目 `lumencortex.json` 指定了 `deepseek/coder`），在全局项下显示一行静默提示：`当前项目已覆盖为 deepseek/coder · [跳至项目设置]`；在项目项旁显示 `[覆盖全局]` 标签及一键“清除项目覆盖”按钮。
- **Workspace Trust 安全门（`ADR-0013`）**：当打开未受信任的第三方代码仓库时，所有 `[项目]` 作用域中可执行命令或重定向请求的配置（`Project Providers`、`Custom Checks`、`MCP Project Config`）强制呈现**锁定只读态**，面板顶部常驻醒目的受控横幅：“此项目来自外部且尚未信任，项目级 Provider 与验证命令已禁用 · `[检查内容并信任此项目]`”，确保克隆一个恶意仓库绝不会自动窃取全局密钥。

---

## 4. `SettingsRegistry` 即时模糊搜索（`⌘F`）

**数据结构设计**（纯静态元数据 + 动态状态引用，不重写各子面板表单）：
```ts
export type SettingApplyTiming = "instant" | "next-run" | "reopen-project" | "restart";
export type SettingScope = "app" | "global" | "project" | "session";

export type SettingRegistryItem = {
  id: string;                 // e.g. "general.density", "agents.maxConcurrent", "editor.fontSize"
  pane: SettingsPane;
  sectionId: string;          // DOM anchor id
  titleKey: keyof AppCopy;
  keywords: string[];         // 中英文别名、CLI 参数名、JSON key（如 "maxAgents", "字体", "proxy"）
  scope: SettingScope[];
  timing: SettingApplyTiming;
  requiresCapability?: keyof Capabilities;
};
```

**搜索交互体验**：
1. 在 Settings 视图任何位置按 **`⌘F`**，焦点瞬间进入左上角搜索框（宽 `200px`，高 `30px`）。
2. 输入关键词（例如输入 `字体`、`timeout`、`信任`、`⌘W`）实时匹配 `title`、`keywords`、`scope`：
   - 若匹配项跨多个面板，左侧导航保留并**在命中的分类旁显示命中数量角标**（如 `工作区与编辑器 (2)`）；或者直接切换右侧为紧凑“搜索结果直达列表”，每条写明路径 `通用与外观 › 密度` + 作用域 + 生效时机。
   - 点击或按 `Enter` 跳转，右侧平滑切入目标面板、自动滚动至目标行，并触发 **`1.5s` `--accent-soft` 定位闪光提示**。

---

## 5. 显式草稿、脏状态、保存与错误展现

### 5.1 显式状态机（替代隐式 DOM 隐藏）

```mermaid
stateDiagram-v2
  [*] --> Clean
  Clean --> InstantApplied: "修改即时生效项 (主题/语言/密度/字体) -> 直接持久化"
  Clean --> DirtyDraft: "修改事务配置项 (Provider/MCP/并发/权限) -> 写入 SettingsDraftStore"
  DirtyDraft --> DirtyDraft: "继续编辑或切换 Tab/Pane -> Tab 与导航点亮 6px 圆点"
  DirtyDraft --> Validating: "点击底部保存栏 [保存更改]"
  DirtyDraft --> Clean: "点击 [放弃修改] -> 恢复 Core 最新快照"
  Validating --> Clean: "Core 校验并写入成功 (更新 Digest) -> 轻提示已保存"
  Validating --> ErrorConflict: "JSON Schema 错误 / 环境变量未设置 / Digest 并发冲突"
  ErrorConflict --> DirtyDraft: "用户在当前草稿修复，或点击 [重载最新配置合并]"
```

### 5.2 两类保存语义的严格视觉区分
| 类型 | 适用项 | 交互表现 | 生效时机标识 |
|---|---|---|---|
| **即时生效型（Instant Apply）** | 主题、语言、UI 密度、终端字号、通知开关 | 开关/分段控件点击即刻写入并改变外观，无需点击“保存”，旁边显示 `已立即生效` 隐式反馈与悬停 `恢复默认`。 | 无 |
| **事务草稿型（Transactional Draft）** | Provider URL/Model/KeyRef、并发数、权限黑名单、MCP 配置、Check 命令 | 修改后：**设置 Tab 标题旁 + 所属导航项右侧同时亮起 `6px` `--accent` 未保存小圆点**；面板底部滑出/浮现高 `44px` 操作条（`有 N 项未保存修改 · [放弃更改] [校验并保存]`）。 | 显式标注 `[下一次 Agent 运行生效]` 或 `[需重新打开项目]` |

### 5.3 错误与设置关联展示规范
- **行内强校验**：URL 格式非法、`{env:API_KEY}` 引用语法错误、并发数字超出 `state.max` ceiling 时，在对应输入框下直接显示 `12px` `--bad` 文字说明，保存按钮进入不可提交态并明确提示错误位置。
- **并发编辑冲突处理**：如果用户在外部编辑器修改了 `lumencortex.json`，保存时 Go Core 比较 `globalDigest / projectDigest` 返回冲突（`coreErrorKey === "conflict"`），界面**绝不静默覆盖外部文件**，而是弹出清晰并排提示条：“磁盘配置文件已被外部更新 · `[加载磁盘最新配置]` `[仍以当前草稿覆盖]`”。
- **交叉设置跳转链**：
  - `通用 > 默认模型` 右侧提供直达按钮 `[配置 Provider ↗]`；
  - `模型与智能体 > 某个 Agent 预设` 若引用了未启用的 Provider，行内直接显示黄色标签 `引用模型未就绪 · [去启用]`；
  - `工具安全 > 项目 Check` 若项目未受信任，直接嵌入 `[去信任工作区]` 锚点。
