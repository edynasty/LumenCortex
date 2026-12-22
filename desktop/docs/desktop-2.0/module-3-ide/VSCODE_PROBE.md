# IDE 工作区：VS Code 工作台可行性探针（V1–V8）

> 状态：已跑通打包探针（2026-11-26）。V1、V2、V3、V5、V6、V7、V8 有打包应用内的实测证据；V4 为 `MANUAL_UAT_REQUIRED`（真实输入法，Owner 做）。
> 依据：[DESIGN.md](DESIGN.md) §2.2–§2.3（`LC-D13`）；探针机制见 [../verification/UI_PROBE.md](../verification/UI_PROBE.md)。

## 1. 目的与边界

用隔离入口验证能否在 LC 的 IDE 工作区里复用 VS Code 工作台（`@codingame/monaco-vscode-api`，MIT）。探针只回答准入问题，不做生产接入：

- 文件、终端、Git 的数据与权限仍在 Core。探针的目录列表经 Wails 桥接调 `ListDir`；**文件内容来自明确标注的内存夹具**（Core 没有内容读取 API，`CORE-REQ-02` 未决）。
- 不运行 Node 后端、第二个运行时、第三方扩展宿主；不直接访问磁盘文件。
- 生产入口不变：`frontend/package.json`、`frontend/src/**`、`main.go`、`scripts/build-macos.sh`、`scripts/build-local-macos.sh` 均未修改（`git diff` 为空；探针构建用 `wails build -s -tags uiprobe`）。
- 探针窗口从不被激活（报告 `document.hasFocus() === false`）；全部操作是页面内 API 与 Wails 桥接，没有发送真实鼠标/键盘事件。

## 2. 组成

| 部分 | 位置 | 作用 |
|---|---|---|
| 探针应用 | `frontend/vscode-probe/` | 独立 `package.json`、`package-lock.json`、`vite.config.ts`；LC 尺寸的槽位外壳 + 台账 HUD；工作台只在 `start()` 时动态 import |
| 构建 helper | `scripts/vscode-probe/build.sh` | 构建探针 dist → 暂存为 `frontend/dist`（原有 dist 备份/恢复）→ `wails build -s -tags uiprobe` → 探针标识/签名/校验 → `build/probe/` |
| 场景 | `scripts/ui-probe/scenarios/vscode-probe/` | 8 个步骤：启动、测量、改宿主尺寸、浅/深主题、台账、键位、收尾；`@screenshot` 取 WebKit 快照 |
| 结果 | 本文 + [screenshots/](screenshots/) | 每个 V 项的状态与证据 |

## 3. 运行环境与证据

| 项 | 值 |
|---|---|
| 机器 | macOS 27.0.1（arm64），Go 1.26.5 |
| 探针包 | `build/probe/LumenCortex Desktop Probe.app`，标识 `com.wails.lumencortex-desktop.probe`，`--version` 报 `probe: true` |
| 构建提交 | `6c2d86450b8a64e80cb7d6256ac0496f58df987d-dirty`（探针工作树，编译时工作区有未提交改动） |
| 运行 | `node scripts/ui-probe/run.mjs --out /tmp/lcx-vscode-probe-run3 --scenario scripts/ui-probe/scenarios/vscode-probe` |
| 结果 | 8/8 步通过；渲染检查 `visible` 且有动画帧；`document.hasFocus() === false` |
| 快照 | WebKit `takeSnapshot`（不需要屏幕录制权限），1440×900 网页内容 |

截图：

| 文件 | 内容 |
|---|---|
| [screenshots/vscode-probe-dark.png](screenshots/vscode-probe-dark.png) | 深色：五个部件挂在 LC 槽位（虚线 + 槽位标签可见），两个编辑器 Tab，真实 Core 目录树 |
| [screenshots/vscode-probe-light.png](screenshots/vscode-probe-light.png) | 浅色：同一工作台，颜色来自 LC token |
| [screenshots/vscode-probe-ledger.png](screenshots/vscode-probe-ledger.png) | 台账 HUD：33 条提供者调用（桥接/夹具）、耗时、错误、时间与 Worker 记录 |

## 4. 准入问题（V1–V8）

| 编号 | 问题 | 状态 | 结论与证据 |
|---|---|---|---|
| V1 | 打包 WKWebView（`wails://`）里能否启动 | **PASS** | 5 个部件全部渲染、无未处理异常；编辑器 Worker 与扩展宿主 Worker 都是 **module** 类型、经 **`wails:` scheme** 加载，消息往返成功；不需要 blob:/data: Worker 变通（见 §5.1） |
| V2 | 部件能否挂进 LC 外壳 | **PASS** | 活动栏 52、侧栏 264、编辑器、面板 208、状态栏 24 的宿主各自挂载部件；宿主改宽/高后部件重排（264→200、208→300，编辑器 650×603→714×511）（见 §5.2） |
| V3 | 体积与冷启动 | **PASS** | 探针自身字节：首屏 23,918 / 8,484 gzip，懒加载工作台 11,217,324 / 2,975,053，Worker 3,092,772 / 970,115；工作台首次进入时加载：动态 import 486ms，start→ready 1,143ms；首屏可交互 2.6s（见 §5.3） |
| V4 | 中文输入法 | **MANUAL_UAT_REQUIRED** | 自动探针不能发真实键盘/输入法事件；Owner 按 §5.4 的步骤在真实激活的探针窗口里做 |
| V5 | 键位归属 | **PASS** | 注册表：650 条 VS Code 默认绑定（570 条单和弦），LC 35 条，27 组冲突；⌘K 是 79 条 VS Code 双和弦命令的前缀；编辑器聚焦时合成按键实测：⌘L→`expandLineSelection`、⌘W→`closeActiveEditor`、⌘P→`quickOpen`…；归属规则见 §5.5 |
| V6 | 主题 | **PASS** | 由 `tokens.css` 的 CSS 自定义属性生成颜色覆盖层，叠在 Default Dark/Light Modern 上；部件实测 `--vscode-editor-background: #141c2b`、`--vscode-foreground: #e9eef7`；深浅截图见 §3 |
| V7 | 数据边界 | **PASS** | 台账 33 条：13 条真实桥接（`/lc-probe`、`/lc-probe/src` 的 ListDir/stat/readdir），20 条夹具（watch/readFile/`.vscode` 缺失目录回退）；`process`/`require` 为 `undefined`，网络记录只有 `wails:` 与 `data:`，无 `file://`（见 §5.6） |
| V8 | 内存 | **PASS（实测增量）** | 探针 WebContent 进程：工作台启动前 36,864 KB → 就绪时 540,944 KB，峰值 554,272 KB；增量约 **+492 MiB**（峰值 +505 MiB）（见 §5.7） |

## 5. 证据详情

### 5.1 V1：打包 WKWebView 里的启动与 Worker

启动步骤返回：

- `placedParts`：`activity=workbench.parts.activitybar`、`sidebar=workbench.parts.sidebar`、`editor=workbench.parts.editor`、`panel=workbench.parts.panel`、`status=workbench.parts.statusbar`；`visibleParts` 五项全为 `true`。
- 编辑器 Tab：`README.md`、`app.ts`（两个 Tab，后一个活动）。
- 页面 `window.onerror` / `unhandledrejection` 记录为空（`errors: []`）。

Worker 记录（页面包装 `Worker` 构造，记录 URL、scheme、type、消息数、加载错误）：

| Worker | 类型 | URL scheme | 消息数 | 加载错误 |
|---|---|---|---|---|
| `editor.worker-jGFy2npI.js` | `module` | `wails:` | 8 | 0 |
| `extensionHost.worker-BoenDwlR.js`（仅脚本加载测试） | `module` | `wails:` | 1 | 0 |

编辑器 Worker 不只“构造成功”：`IEditorWorkerService.computeStringEditFromDiff("const a = 1;" → "const a = 2;")` 返回 `replacements:[{replaceRange:{start:10,endExclusive:11},newText:"2"}]`，耗时 16ms——确实发生了 Worker 消息往返。扩展宿主 Worker 用 `new Worker(url,{type:"module"})` 直接构造，收到 1 条握手消息、无 error 事件（80ms），证明该 scheme 下 module worker 能加载脚本；但**探针不启用扩展宿主**（DESIGN §2.2），这里只验证“能否加载”。

结论：`wails://` 自定义 scheme 在 WKWebView 中支持 module Worker；**不需要** blob:/data: 变通。没有出现 `Worker is not defined`、`SecurityError` 或脚本加载失败。

### 5.2 V2：槽位挂载与 resize

宿主与部件矩形（`measureHosts()`，CSS 像素）：

| 槽位 | 宿主 | 部件 id | 部件尺寸 |
|---|---|---|---|
| activity | 52×817 @ (6,47) | `workbench.parts.activitybar` | 48×817 |
| sidebar | 264×817 @ (64,47) | `workbench.parts.sidebar` | 264×814 |
| editor | 650×603 @ (334,47) | `workbench.parts.editor` | 650×603 |
| panel | 650×208 @ (334,656) | `workbench.parts.panel` | 650×205 |
| status | 1428×24 @ (6,870) | `workbench.parts.statusbar` | 1428×22 |

resize（页面内改宿主，不经真实拖拽）：

| 操作 | 宿主 | 部件 | 连带 |
|---|---|---|---|
| 侧栏 264→200 | 200×817 | 200×814 | 编辑器区随主列变宽 |
| 面板 208→300 | 714×300 | 714×297 | 编辑器宿主 650×603→714×511；内部 `.monaco-editor` 650×549→714×457 |
| 恢复 264/208 | — | — | — |

机制：`attachPart` 把 `part.getContainer()` 放进宿主，装 `ResizeObserver`，尺寸变化时 `part.layout(min(max(host)), …)`。探针因此证明“部件随 LC 外壳槽位尺寸变化”，而不是固定布局。

### 5.3 V3：字节与首次进入时间

通过 `npm run build`（`tsc --noEmit && vite build`；Vite 6.4.3、target safari17、`worker.format:"es"`）后统计 `frontend/vscode-probe/dist`（raw = `stat -f %z`，gzip = `gzip -9 -c | wc -c`）：

| 分组 | 内容 | 原始字节 | gzip 字节 |
|---|---|---|---|
| 首屏 shell | `index.html`、shell JS、shell CSS | 23,918 | 8,484 |
| 懒加载工作台 | `workbench-*.js`（9,396,054）、`workbench-*.css`（605,074）、共享 chunk、布局/主题 JSON、codicon、diff wasm、runner HTML | 11,217,324 | 2,974,825 |
| Worker | `editor.worker-*.js`（348,849）、`extensionHost.worker-*.js`（2,033,854）、worker 子构建的重复 chunk | 3,092,772 | 970,115 |
| 合计 | 33 个文件 | 14,334,014 | 3,953,652 |

- 首屏 shell 不含任何 `@codingame` 工作台代码：`start()` 之前只加载 9,321 字节的 shell JS。
- 这是**探针自身**的字节；相对生产包的新增由负责人对比。`extensionHost.worker`（2.0 MB）只为 V1 的加载证据，生产接入时不应包含；Worker 分组里的重复 chunk 来自 Vite 对两个 worker 入口各打包一次。

首次进入（打包应用，页面 `performance` 时间；`shellPaintedAt` 为外壳首次可点击）：

| 时刻 | 毫秒（自页面起点） |
|---|---|
| shell 首屏可交互 | 2,625 |
| 调用 `start()`（场景第一步） | 2,974 |
| 动态 import 完成 | 3,460（= start 后 **486**） |
| 部件 + 两个 Tab + 主题就绪 | 4,117（= start 后 **1,143**） |

页面 `domContentLoadedEventEnd` 为 145ms；2.6s 里包含探针运行器的渲染门与首步调度，不是纯加载时间。

### 5.4 V4：中文输入法（MANUAL_UAT_REQUIRED）

自动探针不能发送真实键盘/输入法事件（窗口也未激活），只能由 Owner 在真实激活的窗口里做。步骤：

1. `scripts/vscode-probe/build.sh`，打开 `build/probe/LumenCortex Desktop Probe.app`（它会读隔离的 `LCX_UI_PROBE_DIR`；手动打开时没有该变量也可）。
2. 点标题行“打开 IDE 工作台”，等待资源管理器与 `app.ts` Tab 出现。点进编辑器第 3 行末尾。
3. 切到系统拼音输入法，输入 `zhongwen`：确认（a）拼音在编辑器内联显示（组合下划线），（b）候选窗贴着光标而不是屏幕角落或窗口外，（c）按空格选词后只提交一次、无重复字符。
4. 输入 `中文输入法测试`，再在组字过程中按 `⌘L`、`⌘K`：组字期间这些键不应触发面板/命令面板，也不应打断组字（`keymap.ts` 的 `isComposing` 规则）。
5. 在编辑器里选中两行，`⌘L`（若按 §5.5 规则改为 `⌥⌘L`，则测新键）：确认选区被引用进 Agent 面板的 Composer（`RC-NEW-06`）。
6. 对资源管理器重命名、底部面板输入框重复 3–4 步，确认候选窗位置正确。

期望：候选窗在光标附近、组字不丢字、组字期间快捷键不抢键。任何一项失败都按 V4 FAIL 记录，并附输入法、系统版本与截图。

### 5.5 V5：键位归属

注册表对照（打包应用内，编辑器聚焦）：VS Code 默认绑定 **650** 条，其中单和弦 **570** 条；LC `DEFAULT_KEYBINDINGS` **35** 条；归一化和弦后 **27 组**冲突。合成键盘事件（页面内 `KeyboardEvent`，不是 AppKit）在编辑器 textarea 聚焦时实测：

| 和弦 | LC 命令（`native`） | VS Code 默认命令（when） | 合成事件实测 | 建议归属 |
|---|---|---|---|---|
| `⌘K` | `workbench.palette.commands`（native） | 无单和弦；**79** 条双和弦命令以 ⌘K 开头（加注释、格式化选区、显示悬停…） | `defaultPrevented: true`，0 条命令（进入和弦前缀态） | IDE 中给 VS Code（保留 ⌘K 前缀）；LC 命令面板改用 ⇧⌘P |
| `⌃⌘1` | `workbench.mode.agents`（native） | `workbench.action.moveEditorToFirstGroup`（always） | 未执行（见注） | LC（native 菜单独占；负绑定移除 VS Code 默认） |
| `⌃⌘2` | `workbench.mode.ide`（native） | 无 | 未执行 | LC |
| `⌘L` | `agent.ask`（非 native） | `expandLineSelection`（textInputFocus） | 执行 `expandLineSelection` | IDE 中 LC：Ask Agent 改为 `⌥⌘L`；负绑定移除 `expandLineSelection` 的 ⌘L |
| `⌘P` | `ide.quickOpen`（native） | `workbench.action.quickOpen`（always） | 执行 `workbench.action.quickOpen` | 同一效果：LC native 菜单拥有，调用 VS Code `quickOpen`（负绑定避免双触发） |
| `⌘W` | `workbench.tab.close`（native） | `closeActiveEditor`（always）等 3 条 | 执行 `closeActiveEditor` | 编辑器聚焦时 VS Code；焦点不在编辑器时 LC |
| `⌘T` | `workbench.tab.new`（native） | 无（VS Code 新建文件是 ⌘N） | 未执行 | LC |
| `⌘B` | `workbench.view.toggleSidebar`（native） | `toggleSidebarVisibility`（always） | 执行 `toggleSidebarVisibility` | 同一效果：LC native 拥有并调用 VS Code 命令 |
| `⌘J` | `workbench.view.togglePanel`（native） | `togglePanel`（always） | 执行 `togglePanel` | 同上 |
| `⇧⌘F` | `ide.view.search`（非 native） | 探针未加载 search 服务，注册表无该绑定；完整 VS Code 为 `workbench.action.findInFiles` | 未执行 | LC native 拥有（切到 IDE 并打开搜索视图） |
| `F6` | 无 | `workbench.action.focusNextPart`（always） | 未执行（部件焦点服务未完成切换；注册表有绑定） | VS Code |
| `⌘,` | `app.settings`（native） | 无 | 未执行 | LC |
| `⌘N` | `session.new`（native） | `files.newUntitledFile` | （注册表冲突，未列入 spotlight 派发） | Agents 工作区 LC；IDE 工作区 VS Code 新建文件 |
| `⇧⌘P` | `workbench.palette.commands` | `showCommands` + 一条 picker 导航 | （注册表冲突） | 同一效果：LC native 拥有，调用 `showCommands` |
| `⌘1..⌘9` | `workbench.tab.goTo.N` | `focus{Nth}EditorGroup` / `lastEditorInGroup` | （注册表冲突） | IDE 中 VS Code（编辑器组）；Agents 中 LC |
| `⌘[` / `⌘]` | 导航 back/forward | `outdentLines` / `indentLines`（editorTextFocus） | （注册表冲突） | 编辑器聚焦时 VS Code；否则 LC |
| `⌥⌘B` / `⌘I` | 切换辅助侧栏（native / 条件） | 注册表无 | — | LC |

注：`⌃⌘1` 在注册表里有一条 `moveEditorToFirstGroup`，但合成事件没有触发命令（事件未带完整 `keyCode` 映射；VS Code 的 keybinding 解析依赖 `keyCode`，纯 `key` 构造只能覆盖字母/数字的部分路径）。因此“⌃⌘1 冲突”以注册表为准，“是否真的被 VS Code 消费”仍需真机 UAT。

**归属规则（建议写入 `LC-D13` 的实现约束）**：

1. 一个和弦只有一个所有者，按作用域划分：**编辑器文本作用域归 VS Code，工作区/窗口作用域归 LC**。
2. LC 键位表里 `native: true` 的集合由 AppKit 菜单独占（WebView 收不到）；对每条冲突的 VS Code 默认绑定加**负向用户绑定**（`"command": "-<id>"`），避免菜单项禁用/不可用时回退到 VS Code。
3. 效果相同的窗口级键（`⌘B`、`⌘J`、`⇧⌘F`、`⇧⌘P`）由 LC 菜单**单一派发**并调用 VS Code 命令，避免两侧都监听导致双触发。
4. 编辑器文本编辑键（`⌘K` 前缀、`expandLineSelection`、`⌘[`/`⌘]`、`F6`）归 VS Code；因此 LC 的 ⌘K 命令面板在 IDE 中改为 `⇧⌘P`，LC 的 `⌘L` Ask Agent 改为 `⌥⌘L`（或 `⇧⌘L`）。
5. 仅在编辑器聚焦（`editorTextFocus` / `textInputFocus`）时交给 VS Code；焦点在侧栏、面板或 Agent 面板时 LC 处理。组字期间（`isComposing`）一律不处理（`keymap.ts` 已有规则）。
6. 工作区切换键 `⌃⌘1/2` 归 LC（native），不向 VS Code 暴露。

### 5.6 V7：数据边界

代码路径（探针）：

- `frontend/vscode-probe/src/workbench.ts`：`LCProbeFileSystemProvider` 实现 `stat/readdir/readFile/watch`；`listDirectory()` 调 `window.go.main.App.ListDir(rel)`（record → `source:"bridge"`，失败 → `source:"fixture-fallback"`）；`readFile()` 只读 `FIXTURE_CONTENT`（`source:"fixture"`，内容首行标注“探针夹具 / 非磁盘真实文件 / CORE-REQ-02 未决”）。
- `frontend/vscode-probe/src/main.ts`：`appendLedger` 记录 op/path/source/ok/ms；`Worker`、`fetch`、`XMLHttpRequest` 包装只记录，不改变行为。
- 生产桥接：`frontend/src/lib/bridge.ts` 的 `listDir`（`ListDir`）是唯一目录 API；Core 没有文件内容读写 API。

打包运行的台账（33 条）：

| 类别 | 条数 | 例子 |
|---|---|---|
| 桥接成功 | 13 | `readDirectory /lc-probe`（5 项，122ms）、`readDirectory /lc-probe/src`（2 项，35ms）、`stat /lc-probe/README.md`、`readdir /lc-probe/src` |
| 夹具（内容/监视） | 20 | `readFile /lc-probe/src/app.ts`（夹具）、`watch /lc-probe/.vscode`、`.vscode/*.json` 的 `readFile`（夹具） |
| 桥接失败→夹具回退 | 4 | `readDirectory /lc-probe/.vscode` 失败（Core `lstat` 不存在）→ `source:"fixture-fallback"`，HUD 标为“夹具（桥接失败回退）” |

边界检查：

- `typeof window.process === "undefined"`、`typeof window.require === "undefined"`（步 06 返回值）。
- 网络记录（`fetch` + XHR）：scheme 只有 `wails:` 与 `data:`；**没有 `file://`**。`data:` 来自 VS Code 主题/语言资源的内联数据。
- 页面 `location.protocol === "wails:"`；User-Agent 为 `… wails.io`。
- 目录列表来自真实 Core（`ListDir` 返回项目里的 `src`、`docs`、`README.md`、`scratch.txt`、`.lumencortex`）；内容来自夹具并在编辑器首行可见标注。

### 5.7 V8：WebContent 常驻内存

测量方法：`ps -axo pid=,ppid=,rss=,lstart=,command=` 每秒采样一次，运行器与采样器同一命令启动；按“启动时间晚于本次运行、且首次出现”归因到探针的 WebContent。本次只有一个新进程：pid 3470（ppid 1，WebKit XPC，`lstart Thu Nov 26 10:05:55 2026`）。

| 时刻 | RSS |
|---|---|
| 外壳首屏（启动前，t≈+2.6s） | 36,864 KB |
| `start()` 后加载开始（+3.0s） | 85,200 KB |
| 工作台就绪（+4.1s） | 540,944 KB |
| 峰值 | 554,272 KB |
| 运行结束 | 554,240 KB |

增量：就绪时 **+504,080 KB ≈ +492 MiB**；峰值 **+517,408 KB ≈ +505 MiB**。RSS 含共享页与分配器缓存，不等同于净增量；也没有与生产包对比（探针本身即基线）。

### 5.8 附录：27 组冲突全表（打包运行，编辑器聚焦）

| LC 和弦（归一化） | LC 命令 | VS Code 默认命令 |
|---|---|---|
| `shift+mod+p` | `workbench.palette.commands` | `workbench.action.showCommands`、`quickOpenNavigatePreviousInFilePicker` |
| `mod+n` | `session.new` | `files.newUntitledFile` |
| `mod+w` | `workbench.tab.close` | `closeActiveEditor`、`closeGroup`、`restoreAuxiliaryBar` |
| `shift+mod+t` | `workbench.tab.reopenClosed` | `reopenClosedEditor`、`mergeEditor.toggleBetweenInputs` |
| `ctrl+tab` | `workbench.tab.nextRecent` | `quickOpenPreviousRecentlyUsedEditorInGroup`、`quickOpenNavigateNextInEditorPicker` |
| `ctrl+shift+tab` | `workbench.tab.previousRecent` | `quickOpenLeastRecentlyUsedEditorInGroup`、`quickOpenNavigatePreviousInEditorPicker` |
| `alt+cmd+right` | `workbench.tab.next` | `nextEditor`、`quickInput.acceptInBackground` |
| `alt+cmd+left` | `workbench.tab.previous` | `previousEditor` |
| `mod+1`…`mod+8` | `workbench.tab.goTo.1`…`8` | `focusFirstEditorGroup`…`focusEighthEditorGroup` |
| `mod+9` | `workbench.tab.goToLast` | `lastEditorInGroup` |
| `mod+[` | `workbench.navigate.back` | `editor.action.outdentLines` |
| `mod+]` | `workbench.navigate.forward` | `editor.action.indentLines` |
| `mod+b` | `workbench.view.toggleSidebar` | `toggleSidebarVisibility` |
| `mod+i` | `workbench.view.toggleAuxiliary` | `editor.action.triggerSuggest`、`focusSuggestion`、`toggleSuggestionDetails` |
| `alt+mod+b` | `workbench.view.toggleAuxiliary` | `workbench.action.toggleAuxiliaryBar` |
| `mod+j` | `workbench.view.togglePanel` | `workbench.action.togglePanel` |
| `ctrl+cmd+1` | `workbench.mode.agents` | `workbench.action.moveEditorToFirstGroup` |
| `mod+p` | `ide.quickOpen` | `workbench.action.quickOpen`、`quickOpenNavigateNextInFilePicker` |
| `shift+mod+e` | `ide.view.explorer` | `workbench.view.explorer` |
| `mod+l` | `agent.ask` | `expandLineSelection` |

按 §5.5 规则处理：`mod+1`…`mod+9`、`mod+[`/`mod+]`、`mod+l`、`mod+i` 在编辑器聚焦时归 VS Code（LC 的动作只在焦点不在编辑器时生效）；`mod+b`、`mod+j`、`mod+p`、`shift+mod+e`、`alt+mod+b` 效果相同，由 LC 单一派发并调用 VS Code 命令；`mod+n`、`mod+w`、`shift+mod+t`、`ctrl+tab`、`ctrl+shift+tab`、`alt+cmd+←/→` 按工作区切换（Agents 归 LC，IDE 编辑器聚焦时归 VS Code）。

## 6. 限制

- 文件内容不是真实磁盘内容：Core 无内容 API（`CORE-REQ-02` 未决）；目录列表是真实的，内容明确标注为夹具。
- 不运行第三方扩展宿主（DESIGN §2.2）；`extensionHost.worker` 只做脚本加载测试，不代表扩展宿主可用。
- 探针窗口从不激活；真实菜单层、系统全局快捷键、输入法不在自动证据范围（V4、V5 的 AppKit 部分需 Owner UAT）。
- V5 的合成事件只覆盖部分 chord（VS Code 的解析依赖 `keyCode`）；注册表对照是全量的，行为实测是抽样的。
- V3 的新增体积相对生产包由负责人对比；本文只报告探针自身。
- WebKit 快照只有网页内容，没有交通灯；深/浅截图相同布局。
- 生产接入需额外解决：九个部件以外的 title bar / banner、扩展宿主安全面、终端（Core PTY）与状态栏贡献项。

## 7. 实际执行的命令

```bash
# 探针前端
cd frontend/vscode-probe && npm install --no-audit --no-fund      # 45 个包
node node_modules/esbuild/install.js                              # npm 安装脚本白名单跳过了 esbuild postinstall
npm run build                                                     # tsc --noEmit && vite build

# 探针包（零 Go 改动；-s 跳过生产前端构建）
./scripts/vscode-probe/build.sh

# 打包运行（无 native 输入；同时按 PID 采样 WebContent RSS）
node scripts/ui-probe/run.mjs \
  --out /tmp/lcx-vscode-probe-run3 \
  --scenario scripts/ui-probe/scenarios/vscode-probe
```

构建与运行均结束后按 PID 停止：应用由 `run.mjs` 自己退出（脚本收尾 SIGTERM→等待→SIGKILL）；RSS 采样循环用 `kill $spid` 停止；没有使用 `pkill`/`killall`。

## 8. 修订记录

| 日期 | 内容 |
|---|---|
| 2026-11-26 | 建立骨架（目的、组成、V1–V8 待测表、限制） |
| 2026-11-26 | 打包运行填充 V1、V2、V3、V6、V7、V8；V5 注册表与合成事件；V4 交 Owner；补 3 张快照 |
