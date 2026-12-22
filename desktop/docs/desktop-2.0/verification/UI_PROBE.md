# 打包应用验收：UI 探针

> 状态：已落地并跑通冒烟场景（模块 1 切片 S1）；R3（2026-11-24）起支持 WebKit 快照与经窗口服务器的真实输入。模块验收场景随各切片加入 `scripts/ui-probe/scenarios/`；验收引用的运行报告复制在 [runs/](runs/README.md)。

## 1. 为什么需要它

Owner 的要求：每个模块必须在打包后的应用里做真实的视觉与交互验收，自动化测试不能代替。现有的视觉测试运行在 Chromium 里、对着桩数据，证明不了 WKWebView 中的表现，也证明不了真实 Go 适配层与真实 Core 的行为。

S1 时执行本任务的进程没有辅助功能权限，不能向其它进程发送键盘鼠标事件，只能截屏，所以采用"在应用内部执行验收脚本 + 从外部截取窗口"的方式。R3 起该进程有了发送事件的权限（`CGPreflightPostEventAccess` 为真）：步骤可以请运行器经窗口服务器发送真实的鼠标与按键（§4），截图以 WebKit 快照为准（§5）。

## 2. 构成

| 部分 | 位置 | 作用 |
|---|---|---|
| 应用内探针 | 根包，仅在 Go 构建标记 `uiprobe` 下编译 | 轮询一个目录，把其中的脚本在真实 WKWebView 里执行，结果写回文件；提供触发菜单命令、调整窗口尺寸的入口 |
| 探针构建 | `scripts/build-probe-macos.sh` → `build/probe/` | 带标记构建一个独立标识（`…lumencortex-desktop.probe`）的应用包；`scripts/verify-macos-bundle.sh` 默认拒绝探针包，防止它被当成正式构建 |
| 运行器 | `scripts/ui-probe/run.mjs` | 建立隔离的 HOME、夹具项目、本地假模型；后台启动应用；按顺序执行场景步骤；截取窗口；收尾并写报告 |
| 场景 | `scripts/ui-probe/scenarios/<模块>-<切片>/` | 每步一个脚本文件：操作界面、读取状态、返回可断言的结果 |
| 真实输入 | `scripts/ui-probe/native-input.swift`（运行器每次运行时编译） | 步骤返回 `native` 时由运行器执行：鼠标事件经 HID 事件入口发送，按下前做命中测试，落点不在应用窗口上就拒绝执行；按键以 `CGEvent` 投递给应用进程（`postToPid`） |
| WebKit 快照 | 探针构建的 `ProbeSnapshot` | WKWebView 自己渲染页面（`takeSnapshot`）：不需要屏幕录制权限，窗口被遮挡或停放在屏幕外也能用；只有网页内容，没有交通灯 |

## 3. 隔离

探针运行**不得**读写 Owner 的真实数据：全局配置与凭据、正式应用的本地存储、真实项目。做法：独立的 HOME（临时目录）、独立的应用标识、一次性的夹具项目、本地假模型（不发起任何付费模型请求）。隔离的实际证据记录在本文 §6。

## 4. 能证明什么、不能证明什么

| 能证明 | 不能证明 |
|---|---|
| 真实 WKWebView 中的布局、样式、主题、字体（快照） | 按键经 HID 层的路径：系统或其它应用的全局快捷键是否抢键（探针的按键直接投递给应用进程） |
| 真实 Go 适配层 + 真实 Core 的端到端行为（创建会话、运行、消息、持久化、重启恢复） | 输入法组字 |
| 经 AppKit 的真实按键：菜单快捷键的匹配，交给 WKWebView 的按键与应用的键位（步骤返回 `native`） | 真实（付费）模型下的行为 |
| 真实鼠标：标题行拖动窗口、按在 Tab 上不拖动窗口、Tab 拖动重排、点击激活应用 | VoiceOver 的实际朗读；Dock 交互；触控板手势 |
| 多次启动之间的状态恢复（真实退出并重启进程） | 帧率与输入延迟（需要专门的测量，见 `AC-M-04`） |
| | 浮层的毛玻璃（`backdrop-filter`）：WebKit 快照不画它，见下 |

**快照里没有毛玻璃。** 2026-11-27 对照实验（探针包 `18d1072`，`m1-s4` 步骤 01–05 后同一个打开的命令面板；运行记录 [runs/2026-11-27T03-17-59Z-blur-check](runs/README.md)）：`.palette::before` 的计算样式为 `blur(28px) saturate(1.4)` 时拍一张，用样式表改成 `none` 再拍一张，两张整窗逐像素相同（最大差值 0）。即 `takeSnapshot` 不画 `backdrop-filter`（原因是推断：macOS 上它由合成器完成，不在 WebKit 自己的绘制里）。所以快照里浮层（命令面板、菜单、弹出层、Sheet）背后的文字以 `--surface-float` 的 12%（浅色 8%）透明度**清晰**透出，真实窗口里那是模糊后的底色。浮层的可读性不能凭快照判断；真实窗口的样子要等屏幕录制权限（`screencapture`）或由 Owner 目视。

`probe.click`、`probe.key` 等辅助函数是页面内合成的事件，走与真实操作相同的 React 事件处理与应用键位监听，但不经过 AppKit。步骤返回 `native` 时，运行器在该步骤之后发送真实事件，结果作为下一步的 `__NATIVE__`。验收记录里凡依赖 AppKit 的行为，只有经 `native` 执行过的才标 PASS，并写明"真实按键 / 真实鼠标"；其余仍是 OWNER_CHECK。按键投递时应用通常不是活动应用（报告里 `active: false`），真实鼠标按下会激活应用，运行器随后交还激活（`ProbeDeactivate`）。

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
| 指令（文件开头的注释） | `// @screenshot <名>`：步骤成功后截取窗口并写 WebKit 快照；`// @timeout <毫秒>`；`// @reload`：该步骤会重新加载页面，运行器随后重新等待就绪并注入辅助函数；`// @restart`：步骤成功后退出应用并用同一环境重新启动；`// @shown`：该步骤期间窗口整个移到屏幕内（仍不激活），结束后回到停放位置——测帧时用，停放时只有一窄条在屏幕内，WebKit 的分块图层可能只画可见部分 |
| 真实输入 | 步骤返回 `{ native: [{ action: "key", key, modifiers }, { action: "click" / "rightClick" / "drag", x, y, dx, dy }, { action: "bounds" }] }`；坐标是窗口内的点（即页面坐标）；`rightClick` 是副键按下，WebKit 据此发 `contextmenu` |
| 辅助函数 | 查询（`q`、`qa`、`text`、`rect`、`tabs`）、合成操作（`click`、`rightClick`、`type`、`key`、`keyUp`）、等待（`wait`、`sleep`、`settle`）、应用入口（`api` 即绑定的 Go 方法、`menu` 触发菜单命令、`resize` 调整窗口）、渲染检查（`rendered`）、帧测量（`frames`、`motion`，§5.1） |
| 假模型 | 本地 OpenAI 兼容服务：最后一条用户消息含 `[slow]` 时约 10 秒的流式回复，否则立即回复三段。只记录请求的时间与条数，不记录内容 |

**窗口必须真的在渲染。** 应用以后台方式启动（不激活、不抢键盘焦点）。后台窗口被其它窗口遮住时，WebKit 把它当作不可见：`document.visibilityState` 为 `hidden`，动画帧不再触发，进入动画停在第 0 帧——第一次冒烟运行的截图因此是一个空的主区。现在运行器在就绪后把探针窗口设为置顶并移到屏幕右上角，然后**必须**通过渲染检查（`visibilityState === "visible"` 且 1 秒内有动画帧）才开始执行场景，否则整次运行失败。窗口仍然不是活动窗口（`document.hasFocus()` 为 `false`），依赖窗口焦点的呈现可能与真实使用时不同。

### 5.1 帧测量（S5，`AC-M-04`）

`probe.frames(action, ms)`：从动作前一帧起用 `requestAnimationFrame` 记录每一帧的时间，直到动作完成后 `ms` 毫秒；返回每个间隔（何时结束、多长）、动作改变状态所用的时间（`applied`），以及动作后第一帧时正在运行的动画（关键帧按名字、过渡按属性）。最后一项让"过渡根本没开始"的测量不能冒充流畅：场景对每次运行检查规格要求的动画确实在跑，也检查不该跑的没跑。

采样只有动作后的一帧，所以"动作完成"必须是要检查的东西已经画出来的时刻。切回对话 Tab 时消息要再向 Core 取一次、几帧之后才画出，`m1-s5/03` 的 `tabSwitch` 因此等到对话里有可见的消息才算完成（`S5-IR-O01`：原先在 Tab 选中时就算完成，采样时消息还没画出，"不重播"的检查不可能失败；改后在撤掉 `a2ed26c` 的探针包上红，见 [runs/](runs/README.md) `2026-11-27T05-12-21Z-m1-s5-red`）。

`probe.motion(runs, duration)`：把同一过渡的多次运行合并（单次运行只有约 30 个间隔，一个慢帧就能左右第 95 百分位），分成三段：

| 段 | 内容 | 界限（[../LC_DESKTOP_MOTION_SPEC.md](../LC_DESKTOP_MOTION_SPEC.md) §5） |
|---|---|---|
| `response` | 命令发出到状态改变后画出的第一帧结束，取各次运行的最大值。`rAF` 的时间戳是一帧开始处理的时刻：`applied` 之后的第一个时间戳开始画新状态的那一帧，第二个时间戳是它的结束，所以取 `applied` 之后的第二个间隔的终点（`S5-IR-O02` 问过：代码与本行一致） | ≤ 100 ms |
| `moving` | 其后到 `applied + duration + 一帧` 的间隔，即新状态画出之后的第二帧起：过渡运行期间，一个长间隔就是看得见的卡顿 | 第 95 百分位 ≤ 20 ms |
| `all` | 测量窗口内的全部间隔，照录 | — |

能证明的：真实 WKWebView 在这台机器上、窗口在屏幕内但不是活动窗口时的帧节奏。不能证明的：活动窗口（`document.hasFocus()` 为真）下的节奏、ProMotion 屏幕上 120 Hz 的节奏（`rAF` 间隔约 16.7 ms，说明测量时以 60 Hz 合成）、观感本身。帧时间与机器负载有关，所以场景把超出界限的项写进 `budget`，不作为失败；判定写在验收记录里。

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

### 6.1 2026-11-25 补充：继承的环境

| 检查 | 结果 |
|---|---|
| 终端 Shell 的启动文件 | `open` 把运行器进程的环境带给应用。运行器所在的环境设置了 `ZDOTDIR`（指向 Owner 的主目录），探针终端里的 zsh 因此执行了 Owner 的 `~/.zshenv`，`HOME` 已隔离也没用（`M3-L02`，`m3-panel/08` 的快照可见该文件的报错与 jenv 的输出）。运行器现在把 `ZDOTDIR` 也指向隔离的主目录；修复后同一步骤的终端只显示系统默认的提示符（[runs/](runs/README.md) 中 12:47 与 13:07 两次 `m3-panel` 运行） |
| 其它继承的环境变量 | 如 `SSH_AUTH_SOCK`、`GIT_*` 仍随 `open` 传入应用及其终端。场景不使用 ssh，也不执行交互式 git，没有处理 |
| 系统权限 | 2026-11-25 检查执行进程：发送事件（`CGPreflightPostEventAccess`）与辅助功能（`AXIsProcessTrusted`）为真，屏幕录制（`CGPreflightScreenCaptureAccess`）为假（11-24 时为真）。`screencapture` 因此在当天的运行里都失败（报告记有失败的命令）；WebKit 快照不需要该权限，不受影响 |
