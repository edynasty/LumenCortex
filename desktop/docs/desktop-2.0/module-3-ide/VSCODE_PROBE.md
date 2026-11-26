# IDE 工作区：VS Code 工作台可行性探针（V1–V8）

> 状态：进行中（`PENDING` 行为尚未在打包应用里验证）。范围：`frontend/vscode-probe/` 与 `scripts/vscode-probe/`，隔离入口，不进生产包。
> 依据：[DESIGN.md](DESIGN.md) §2.2–§2.3（`LC-D13`）；探针机制见 [../verification/UI_PROBE.md](../verification/UI_PROBE.md)。

## 1. 它是什么

一个隔离的打包探针：用 `@codingame/monaco-vscode-api` 的 views 模式把 VS Code 工作台的部件（活动栏、侧栏资源管理器、编辑器、底部面板、状态栏）分别挂进 LC `AppShell` 尺寸的宿主槽位；文件系统提供者只经 Wails 桥接与 Core 交互，文件内容来自明确标注的内存夹具（`CORE-REQ-02` 未决）；颜色主题由 LC 的设计 token 生成；键位归属与 LC 键位表对照。

生产入口不变：`frontend/package.json`、`frontend/src/**`、`main.go`、`scripts/build-macos.sh`、`scripts/build-local-macos.sh` 均不修改。探针有自己的 `frontend/vscode-probe/package.json`、锁文件与 Vite 配置；探针构建 helper 把探针 dist 暂存为内嵌资源后以 `uiprobe` 标记构建探针包。

## 2. 组成

| 部分 | 位置 | 作用 |
|---|---|---|
| 探针应用 | `frontend/vscode-probe/` | 独立 `package.json` / `package-lock.json` / `vite.config.ts`；外壳槽位、台账、懒加载的工作台 |
| 探针构建 | `scripts/vscode-probe/build.sh` | 构建探针 dist → 暂存为 `frontend/dist` → `wails build -s -tags uiprobe` → 探针标识、签名、校验 → `build/probe/` |
| 场景 | `scripts/ui-probe/scenarios/vscode-probe/` | 在真实打包 WKWebView 中执行步骤，WebKit 快照取证；不使用 `native` 输入 |
| 结果 | 本文 + [screenshots/](screenshots/) | 每个 V 项的状态与证据 |

## 3. 准入问题与证据（V1–V8）

| 编号 | 问题 | 通过条件 | 状态 | 方法与证据 |
|---|---|---|---|---|
| V1 | 打包 WKWebView（`wails://`）里能否启动 | 部件渲染、无未处理异常；编辑器/扩展 Worker 可加载 | PENDING | 打包运行 + WebKit 快照；页面记录 `window.onerror`/`unhandledrejection` 与 Worker 构造（type、URL scheme、加载错误、消息数） |
| V2 | 部件能否挂进 LC 外壳 | 编辑器、侧栏、面板、状态栏各自挂到槽位；resize 宿主后部件重排 | PENDING | `attachPart` 到独立宿主；页面内改宿主尺寸后测宿主与部件矩形 |
| V3 | 体积与冷启动 | 记录新增包体积；首次进入 IDE 时才加载工作台 | PENDING | 构建产物按 首屏 / 懒加载工作台 / Worker / CSS 分类统计原始与 gzip 字节；打包应用的导航起点→工作台就绪时间 |
| V4 | 中文输入法 | 编辑器内拼音组字、候选窗位置正确 | PENDING | MANUAL_UAT_REQUIRED：真实输入法步骤交 Owner |
| V5 | 键位归属 | 编辑器聚焦时哪些键归 VS Code、哪些归窗口 | PENDING | VS Code 默认键位注册表与 LC `DEFAULT_KEYBINDINGS` 归一化对照；冲突表 + 归属规则 |
| V6 | 主题 | 由 LC token 生成深浅两套主题 | PENDING | 读 `tokens.css` 自定义属性 → VS Code 颜色 id 覆盖层；深/浅截图 |
| V7 | 数据边界 | 文件系统提供者只经桥接访问 Core；无 Node、无直接文件访问 | PENDING | 提供者代码引用 + 打包运行的调用台账；`fetch`/XHR 记录确认无 `file://`；`process`/`require` 缺失 |
| V8 | 内存 | 打开 IDE 后常驻内存增量 | PENDING | 打包运行中，工作台启动前后 WebContent 进程 RSS/`ps` 差值（按启动时间归因） |

## 4. 已知限制

- 文件内容不是真实磁盘内容：Core 没有文件内容读取 API（`CORE-REQ-02` 未决），探针用内存夹具并在编辑器内容与侧栏标注。
- 不运行第三方扩展宿主（DESIGN §2.2）；扩展 Worker 只验证脚本能否在该 scheme 下加载。
- 探针窗口从不是活动窗口（`document.hasFocus() === false`）；需要真实激活/焦点/输入法的行为不在自动证据范围内。
- 键位只对照注册表与页面内合成事件；AppKit 菜单层与系统全局快捷键不在探针路径（V5 的真机部分需 Owner UAT）。
- V3 的“新增”相对值由负责人用生产包对比；本文只报告探针自身的字节。

## 5. 修订记录

| 日期 | 内容 |
|---|---|
| 2026-11-26 | 建立骨架：目的、组成、V1–V8 待测表、限制 |
