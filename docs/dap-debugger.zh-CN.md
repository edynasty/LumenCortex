# DAP 程序调试

DAP 调试的是 Agent 正在开发或运行的目标程序；暂停 Agent 自身执行应使用 [Agent 执行调试器](agent-debugger.zh-CN.md)。

生产 DAP 通信实现位于 `internal/debugger/dap`。

## CLI 与 ACP 会话

在 `lumencortex.yaml` 或兼容的 `lumencortex.json` 中设置 `features.dap`。例如，希望在 ACP 中按需开启调试，但不允许附加进程或执行任意表达式，可在全局配置中写入：

```json
{
  "features": { "dap": "on-demand" },
  "dap": {
    "discover": true,
    "maxSessions": 4,
    "lifetimeSeconds": 900,
    "allowAttach": false,
    "allowEvaluate": false
  }
}
```

- `off`（默认）：不创建调试管理器、不探测适配器、不授权。`/debug on` 不能绕过此设置。
- `on-demand`：在受信任的工作区中，必须通过 ACP 的 `/debug on` 明确授权当前会话。普通提示词即使要求调试，也不会触发授权。非交互式 CLI 不支持斜杠命令，因此此模式下 `agent` 和 `resume` 不会自动获得调试权限。
- `auto`：受信任、`full` 且适配器可用时，模型可用 `use_extension` 的 `action: "describe"`、`extension: "debugger"` 激活调试，再用 `action: "call"` 调指定方法。`/debug off` 阻止自动激活。
- `always`：在受信任的工作区中，CLI 的 `agent`、`resume` 和 ACP 会话自动获得权限，但不会自动启动目标程序。

在 ACP 中，`/debug status` 查看当前状态，`/debug off` 撤销授权并关闭本会话拥有的适配器，对 `always` 也有效。该操作仅影响当前会话绑定，不修改配置，也不影响后续重新绑定；策略允许时可用 `/debug on` 再次开启。授权不跨会话共享。只有工作区受信任、会话已授权且策略为 `full` 时，Agent 才能看到 `debug_start` 等调试工具，常规工具过滤规则仍然生效。

适配器命令和权限只读取全局 `dap` 配置。在受信任的工作区启用调试后，引擎打开时默认探测已安装的 LLDB、Delve、debugpy 和 js-debug；即使按需授权尚未开启，也会探测，但不会安装软件。将 `discover` 设为 `false` 可仅使用 `dap.adapters`，每项指定唯一的 `id`、`language` 和可执行文件绝对路径 `command`（IntelliJ MCP 配置见下文）。自定义适配器优先于同名预设。默认最多同时调试 4 个目标（可设 1–16），受信任工作区默认运行上限 3600 秒（可设 1–3600），表达式求值默认允许，`allowEvaluate: false` 可关闭。探测成功不代表平台沙箱一定允许启动。

`allowAttach` 只允许附加到当前 Run 在同一沙箱内预先启动的目标，不能指定任意 PID 或网络端点。关闭 `allowEvaluate` 时仍可按名称读取可见变量，但不能执行任意表达式或设置条件断点。两项权限默认均关闭。

## 通信和进程管理

- 使用严格的 CRLF + Content-Length 消息格式。
- Header 最大 8 KiB，单条消息最大 4 MiB。
- 同时最多处理 64 个未完成请求。
- 响应必须与请求的命令和序号对应。
- 普通输出事件进入有界队列；关键事件无法入队时关闭连接，不能静默丢失调试状态。
- 取消、连接断开、Adapter 退出或 Owner 关闭时，会清理受管理的进程。

Linux 管理器要求 cgroup 隔离。只有进程组、没有 cgroup 的环境不能宣称已完整清理脱离父进程的后代。

## 沙箱

DAP 复用 Eval 的程序启动和权限配置，不另建解释器或 RPC 系统。Host 明确指定 Adapter、工作区、私有目录和环境变量；默认不继承宿主凭据。

Linux 程序调试必须先验证调用方隔离；无法确认隔离时拒绝启动。在 CLI 或 ACP 宿主环境中，将 `LCX_EVAL_BUBBLEWRAP` 设为 root 所有的专用 Bubblewrap 可执行文件绝对路径，并设置 `LCX_EVAL_REQUIRE_CALLER_ISOLATION=true`。启动器仍须确认其他调用方不能借用该权限，环境变量不能绕过隔离检查或 cgroup 要求。

macOS 仅为目标程序调试授予受限的调试权限，普通 Eval Worker 不会获得这些权限。调试进程只能向自己的沙箱进程发送信号，不能借此控制用户的其他进程。

## 停止与会话结束

Stack Frame、Scope 和 Variable 引用都绑定创建它们的 Stop Epoch。程序再次暂停后，旧引用会被拒绝，避免把过期变量编号发给 Adapter。

Adapter 自行退出时记录 `debug.session.lost`；Host 主动断开、撤销权限、Run 结束或 Manager 关闭时记录 `debug.session.stopped`。

## 已有验证及限制

历史证据覆盖 LLDB、Delve、debugpy、Node Adapter、请求乱序、消息格式错误、取消、进程崩溃和 Desktop 后端联调。

这些记录不能替代当前目标平台的实机验收。原生 Wails 交互和 Linux Adapter 验收必须分别确认。

## IntelliJ MCP

IntelliJ 通过显式配置的 Host-only MCP Server 接入，不允许模型任意控制 IDE。服务必须绑定指定工作区；Core 复用现有 MCP Registry，并限制会话、断点、状态读取和清理。IDE 进程使用 IDE 自身的 Host 权限，不属于 DAP 沙箱。

Desktop 通过 `LCX_DEBUG_CONFIG` 指定的绝对路径读取 Host 配置；相对路径、未知字段和超大配置会被拒绝。
