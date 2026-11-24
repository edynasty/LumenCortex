# 打包应用验收：UI 探针

> 状态：已落地并跑通冒烟场景（模块 1 切片 S1）。模块验收场景随各切片加入 `scripts/ui-probe/scenarios/`。

## 1. 为什么需要它

Owner 的要求：每个模块必须在打包后的应用里做真实的视觉与交互验收，自动化测试不能代替。现有的视觉测试运行在 Chromium 里、对着桩数据，证明不了 WKWebView 中的表现，也证明不了真实 Go 适配层与真实 Core 的行为。

而执行本任务的进程在这台机器上没有辅助功能权限，也不能向其它进程发送键盘鼠标事件，只能截屏。所以采用"在应用内部执行验收脚本 + 从外部截取窗口"的方式。

## 2. 构成

| 部分 | 位置 | 作用 |
|---|---|---|
| 应用内探针 | 根包，仅在 Go 构建标记 `uiprobe` 下编译 | 轮询一个目录，把其中的脚本在真实 WKWebView 里执行，结果写回文件；提供触发菜单命令、调整窗口尺寸的入口 |
| 探针构建 | `scripts/build-probe-macos.sh` → `build/probe/` | 带标记构建一个独立标识（`…lumencortex-desktop.probe`）的应用包；`scripts/verify-macos-bundle.sh` 默认拒绝探针包，防止它被当成正式构建 |
| 运行器 | `scripts/ui-probe/run.mjs` | 建立隔离的 HOME、夹具项目、本地假模型；后台启动应用；按顺序执行场景步骤；截取窗口；收尾并写报告 |
| 场景 | `scripts/ui-probe/scenarios/<模块>-<切片>/` | 每步一个脚本文件：操作界面、读取状态、返回可断言的结果 |

## 3. 隔离

探针运行**不得**读写 Owner 的真实数据：全局配置与凭据、正式应用的本地存储、真实项目。做法：独立的 HOME（临时目录）、独立的应用标识、一次性的夹具项目、本地假模型（不发起任何付费模型请求）。隔离的实际证据记录在本文 §6。

## 4. 能证明什么、不能证明什么

| 能证明 | 不能证明 |
|---|---|
| 真实 WKWebView 中的布局、样式、主题、字体、动效的静态结果（截图） | 真实键盘事件经系统菜单加速键的路径；输入法；系统级快捷键拦截 |
| 真实 Go 适配层 + 真实 Core 的端到端行为（创建会话、运行、消息、持久化、重启恢复） | 真实（付费）模型下的行为 |
| 前端对菜单命令的处理；网页层的键位解析（合成按键） | VoiceOver 的实际朗读；Dock 交互 |
| 多次启动之间的状态恢复 | 帧率与输入延迟（需要专门的测量，见 `AC-M-04`） |

探针里的点击与按键是在页面内合成的事件。它们走的是与真实操作相同的 React 事件处理与应用键位监听，但不经过 AppKit。凡依赖 AppKit 的行为，一律标为 OWNER_CHECK，不标 PASS。

## 5. 使用

```bash
scripts/build-probe-macos.sh                                   # → build/probe/LumenCortex Desktop Probe.app（git 忽略）
node scripts/ui-probe/run.mjs --scenario scripts/ui-probe/scenarios/smoke
#   可选：--app <应用包> --out <运行目录> --keep（保留隔离的 home 与夹具项目）
```

| 项 | 说明 |
|---|---|
| 运行目录 | 默认 `/tmp/lcx-ui-probe/<时间戳>/`：`home/`（隔离的 HOME）、`project/`（夹具 Git 项目）、`probe/`（收件 / 发件目录）、`artifacts/`（截图、`report.md`、`report.json`、应用的标准输出） |
| 场景 | 目录下按文件名顺序执行的 `NN-名称.js`；每个文件是一个异步函数的函数体，用 `window.probe` 的辅助函数操作界面，`return` 一个可序列化的结果；返回对象里 `pass === false`、抛出异常或超时都算失败，运行器随即截图并停止 |
| 指令（文件开头的注释） | `// @screenshot <名>`：步骤成功后截取窗口；`// @timeout <毫秒>`；`// @reload`：该步骤会重新加载页面，运行器随后重新等待就绪并注入辅助函数 |
| 辅助函数 | 查询（`q`、`qa`、`text`、`rect`、`tabs`）、合成操作（`click`、`rightClick`、`type`、`key`、`keyUp`）、等待（`wait`、`sleep`、`settle`）、应用入口（`api` 即绑定的 Go 方法、`menu` 触发菜单命令、`resize` 调整窗口）、渲染检查（`rendered`） |
| 假模型 | 本地 OpenAI 兼容服务：最后一条用户消息含 `[slow]` 时约 10 秒的流式回复，否则立即回复三段。只记录请求的时间与条数，不记录内容 |

**窗口必须真的在渲染。** 应用以后台方式启动（不激活、不抢键盘焦点）。后台窗口被其它窗口遮住时，WebKit 把它当作不可见：`document.visibilityState` 为 `hidden`，动画帧不再触发，进入动画停在第 0 帧——第一次冒烟运行的截图因此是一个空的主区。现在运行器在就绪后把探针窗口设为置顶并移到屏幕右上角，然后**必须**通过渲染检查（`visibilityState === "visible"` 且 1 秒内有动画帧）才开始执行场景，否则整次运行失败。窗口仍然不是活动窗口（`document.hasFocus()` 为 `false`），依赖窗口焦点的呈现可能与真实使用时不同。

## 6. 隔离与运行证据

2026-11-24，macOS 27.0.1（arm64），探针包 `build/probe/LumenCortex Desktop Probe.app`（标识 `com.wails.lumencortex-desktop.probe`，`--version` 报告 `probe: true`）。

| 检查 | 结果 |
|---|---|
| 默认构建不含探针 | 默认标记下 `*App` 没有任何以 `Probe` 开头的方法，`--version` 没有 `probe` 字段（Go 测试）；`scripts/build-macos.sh` 的产物同样没有 |
| 探针包不会被当成正式构建 | `scripts/verify-macos-bundle.sh` 对探针包：标识不符即失败；即使指定了探针标识，没有 `LCX_ALLOW_PROBE_BUNDLE=1` 仍然失败 |
| Owner 的全局配置未被读写 | `~/.config/lumencortex/` 的清单与最新修改时间在运行前后一致；应用内读到的全局配置路径位于运行目录的 `home/` 下 |
| 正式应用的本地存储未被触及 | `~/Library/WebKit/com.wails.lumencortex-desktop` 的最新修改时间在运行前后一致 |
| 探针的本地存储的去向 | 运行目录的 `home/Library/WebKit/com.wails.lumencortex-desktop.probe/`；Owner 的 `~/Library` 下运行前后都不存在带 `.probe` 的目录 |
| 没有付费模型请求 | 配置里唯一的模型指向本地假模型；密钥是环境变量引用（配置的 Schema 不接受明文密钥） |
| 渲染检查 | 通过（`visible`、有动画帧）；`document.hasFocus()` 为 `false` |
| 冒烟场景 | 5 步全部通过；截图显示真实的"新对话"页（中文界面、深色主题、1440×900） |
| 收尾 | 应用与假模型按 PID 结束；运行目录里的 `home/`、`project/` 被删除 |

没有验证的：钥匙串等不随 `HOME` 变化的系统服务（探针不使用凭据库）。
