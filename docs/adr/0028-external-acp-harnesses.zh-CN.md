# ADR-0028：外部 ACP 引擎由 Core 作为运行执行器托管

- **状态：** 已接受
- **日期：** 2026-12-28
- **负责人：** LumenCortex 维护者
- **取代 / 被取代：** 无

## 背景与本机证据

macOS arm64 上，`~/.bun/bin/omp` 19.8.15 提供 `omp acp`（stdio，无专用参数），`~/.local/bin/agy` 1.6.4 提供 `agy acp`（默认 stdio，可用 `--login`、`--sandbox`、`--process-per-session`、`--add-dir`、`--agent`、`--app-data-dir` 等）。不需监听端口。探测使用干净目录和白名单环境，未发送模型 Prompt。

两者均声明协议 1、load、resume、list、fork、close、图片、嵌入上下文和 HTTP MCP；OMP 另有 SSE，Antigravity 另有音频。新建、用 `session/set_config_option` 设置当前模式和跨进程加载均返回 select 型 `configOptions`。OMP 有 `model`（22）、`thinking`（6）、`mode`（2）；Antigravity 有 `model`（8）、`thought_level`（4）、`mode`（4）及旧版 models/modes。这些是观测值，不是默认值。空 HOME 下，`agy` 握手通过而新建返回 -32000 Authentication required；`omp` 有模式和思考但无模型。不能根据 `authMethods` 存在就判定未登录。区分缺少程序、需登录、未配置完成、信任与协议错误。终端只运行 `omp login` 或 `agy acp --login`，不执行对端提供的 shell 字符串。

## 决策与边界

`输入框 → Wails → backend → UDS → host/hostapi → Engine/RunSupervisor → stdio ACP 子进程`。Core 持有权威，Desktop 只做交互展示（DT-08，0 coreCalls）。外部引擎管理模型、策略、工具和上下文，不管理 LCX 的历史；它不是 Provider。`internal/acp` 方向相反，其分发器依赖 runtime、自行持有会话并丢弃回调错误。复用 NDJSON、原始 ID、有界帧和单写者原则，不复用服务端生命周期与为图片设计的大缓冲。优先复用现有进程托管设施。

- Host API 1.10 通过增量协商承载引擎、动态选项值、初始化探测、有界实时视图和单次审批。创建时锁定来源，禁止跨引擎续聊；旧数据无来源视为 `lcx`。上下文创建、Worktree、Start 意图、命令回执、停止、分页消息、会话行和持久事件游标仍使用同一权威。重连时读取实时视图并按原游标对账，不把 load 重放写回历史。实时视图不是第二套事件存储。
- 用户选择或刷新时才探测。发送前协商，按对端选项校验并消费替换后的完整列表。使用 `session/new` 或在绑定目录下加载已有远程会话 ID。加载失败不另起空白会话；结果不明不重放 Prompt。探测不得触发对话。
- `已创建 → 已准入/运行中 → 完成 | 失败 | 中断`。沿用运行锁、epoch、Worktree 租约和回执提交准入。只有确认正常结束的回答才能与成功状态一起提交。意外 EOF、坏帧、初始化失败或非成功停止不能算成功。取消或超时先发 `session/cancel`，再限时终止并回收进程组，管道堵塞也要回收，不接纳残缺回答。进程组有崩溃守护。daemon 死亡后由下次打开时的对账把失主运行标记为中断，不能恢复成功。macOS 下主动脱离进程组的后代不在组级隔离范围内。
- ⌘W 隐藏、WebView 刷新、Desktop 重启均不拥有或取消子进程。daemon 关闭则取消所属运行，回合结束不留后台 ACP 执行权。审批只对一个会话、运行和回调有效；只能选择已提供选项，过期或取消时拒绝。

## 信任、持久化与真实能力

按 ADR-0005 / 0013，启动（含探测）前核验规范项目路径的全局信任；`cwd` 由受租约保护的会话目录决定，不接受前端任意目录。只解析已知工具或全局覆盖，支持 `execution.pathPrepend` 和 GUI 常见绝对目录。禁用 shell 拼接，不继承 Provider 凭证，不暴露原始 stderr 和错误体。MCP 属于显式授权，仅转发已选择且已启用的可信 `mcp.yaml` 条目，遵守协商能力（stdio 的 name/command/args/env 名值对；HTTP/SSE 的 type/url/header 名值对）。不隐式转交凭证库或环境密钥。外部二进制以用户身份运行，并非 LCX 沙箱。客户端不声明文件或终端执行能力，拒绝 `fs/*`、`terminal/*` 反向请求；附件路径含符号链接按 checkout 边界检查（`toolset.ErrPathEscape`）。选区作为用户引用。

SQLite 格式 36 在 `sessions` 独立列保存执行器、远端会话 ID 和首轮附件路径。旧会话一律归属 `lcx`，即便宿主曾自行写入 `metadata.harness`。仍有外部会话时拒绝降级，避免丢失绑定。沿用运行检查点记录来源。只把已接纳且开启持久化的展示思考写入 `session_messages.reasoning_text`，读取沿用来源撤回围栏。思考不进 JSON、Echo、事件、任务状态、压缩、记忆、恢复或后续 Prompt。外部工具、计划和差异是有界展示数据，不是原生执行或验证证据。不伪造 AnchorFold、Light、EffectivePrompt、用量、原生委派或工具策略（ADR-0026 第 12 条）。

## 备选与代价

只扩展 Wails 虽少改契约，却引入第二套运行、历史和游标，生命周期还依赖窗口。Desktop 持进程而 Core 建影子运行则有崩溃、审批和双阶段对账问题。把 ACP 包成 Provider 会重复上下文与工具循环并误导恢复。Core 托管的代价是 minor 协商、夹具、每回合一个进程及对端独立存储；收益是 CLI 和未来多端可共用同一生命周期。删除 LCX 历史不代表擦除其他应用的数据。

## 验证与文档

冻结旧 schema；检查 Host 夹具、Desktop 调用基线和零直调。用假 stdio 对端覆盖审批、配置、重放、路径、思考、取消、崩溃与重开，在竞态检测下验证。验收四档视口及安装后的程序。实机探测不能证明推理、额度或计费可用。本文及 ADR 索引记录决策。
