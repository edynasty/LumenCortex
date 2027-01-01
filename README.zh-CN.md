<p align="center">
  <img src="docs/assets/brand/lumencortex-app-icon.png" alt="LumenCortex Desktop 应用图标" width="112">
</p>

<h1 align="center">LumenCortex</h1>

<p align="center"><strong>认知型编程 Agent Harness</strong></p>

[English](README.md) | **简体中文**

LumenCortex 是面向长周期软件开发任务的认知型编程 Agent 系统，结合证据驱动的记忆、有界注意力、受控 Agent 执行、代码编辑、调试、评估和工作流验证。

LumenCortex 是拥有自身认知架构的 Coding Agent Harness，不绑定单一模型供应商，也不是对其他 Agent 框架的简单复刻。

> Graph is Memory. Light is Attention. Decision is Judgment. Think is Deliberation. Agent is Execution.
>
> 图是记忆，Light 是注意力，Decision 是判断，Think 是深度推理，Agent 是执行。

<p align="center">
  <img src="docs/assets/architecture/system-architecture.png" alt="LumenCortex 系统架构" width="100%">
</p>

[查看完整尺寸的系统架构图](docs/assets/architecture/system-architecture.png)。

## 当前源码与发布基线

快照：**2026-11-16**。已核实的 GitHub main 为 `00344b5`，Go Harness 代码基线仍为 `208ad6b`。本工作树是 **Cognitive Core v1.0 独立整合候选**，`integ/cognitive-core-v1-20261116` 基于 `8c30f75`，不是 main 或 Release。精确提交和验证见[整合报告](docs/reports/FINAL_COGNITIVE_CORE_V1_REPORT.zh-CN.md)。认知能力版本、Go Engine 标识、Core Tag 和 Desktop 依赖是不同版本面。

候选包含 Astra、Fable、Carbon、Opus 修复。[Finding Ledger](docs/cognitive-core/finding-ledger.md)区分各轮实施、自验和独立复核证据，历史报告保持不变。本轮不实施 Context Space，不新增 Migration 0018。

| 范围 | 当前基线 |
|---|---|
| Go Runtime 代码基线 | `208ad6b`，Agent Harness Core 已合入 `main`。 |
| 最新 Core Release Tag | `v0.1.4`，Commit `42ee234`，早于当前 `main`。 |
| 本源码树的 Go Engine 标识 | `0.4.0-preview`（`runtime.GoRuntimePreviewVersion`），这不是新的 Git Release Tag。 |
| Desktop `main` | `4a6c2f3`。 |
| Desktop Core 依赖 | `v0.1.4`，尚未升级到包含 Core `208ad6b` 的新 Release。 |

Go Runtime 代码基线 `208ad6b` 新于 `v0.1.4`，目前尚未打新的 SemVer Tag；后续纯文档提交不会改变该代码基线。不能把 `v0.1.4` 模块等同于当前 `main`。Desktop 必须在 Core 发布新的精确版本后再升级依赖。

## Runtime 决策：只使用 Go

**Go 是 LumenCortex 唯一正式生产 Runtime。** 新的 Runtime 行为、生产集成和正式验收证据都必须以 Go 实现为准。

Core 只使用 Go Runtime。已移除的 Node.js 原型可从 Git 历史查看。

独立 CLI、ACP 服务和 Desktop 随附的守护进程统一使用 `cmd/lcx` 入口。`main` 的预览构建不等于已打标签的发行版。

## Core 当前能力

当前 Core `main` 包含 `208ad6b` 的 Go Agent Harness 代码基线。

### Agent 执行与工作流

- 多轮 Agent 执行、Provider Adapter、持久化 Session、恢复、取消和 Run 生命周期管理。
- Workspace 文件读取、搜索、写入、精确替换和经过校验的多文件 Patch。
- Workflow Contract：Facts、Actions、Routes、Outcomes、Gates、审批和交付验证。
- 工具权限、Workspace Trust、有界 Shell 输出和托管进程生命周期。
- 支持 stdio、Streamable HTTP、SSE 的 MCP，LSP 导航、诊断与受保护的符号 Rename、Skills、Subagents 和并行 Session。

### 编辑与代码智能

- 统一的、基于 Revision 的 Editing Engine。
- Hashline 锚点、过期 Revision 拒绝、Compare-and-Swap 写入、Write Lease 和原子多文件应用。
- Go AST 结构化编辑和作用域感知符号 Rename。目前 AST 编辑仅针对 Go；其他语言使用已有的 LSP 导航和受保护 Rename。Go 版 LSP Code Actions 尚未实现。

### 调试与 Eval

- 基于 DAP 的 Debug Session，支持 Adapter 生命周期、Stop Epoch 校验、调用栈/变量检查和受控执行。
- 持久化 Python / JavaScript Eval Kernel、Artifact 传递、Session 隔离和托管进程清理。
- Agent Hub 任务状态、Worker 消息、Pause / Cancel、Handoff 和基于 Lease 的所有权管理。

平台限制必须明确：容器测试不能证明 Linux 真实 DAP Adapter、主机/VM cgroup 和 UID Broker 已验收；原生交互式 Wails 验收属于 Desktop 单独的发布门禁。macOS RSS 监督不是硬内存限制。JavaScript 强制中断可能丢弃 Worker 及其内存状态。具体边界见对应设计和发布门禁文档。

### 认知运行时

- main `00344b5` 已有 Context Graph、Notes/Recall、Attention Light 和只读 Governor 基础。
- **本候选**统一范围、时间、证据、信念版本和依赖，提供任务相关召回与证据判断；未知、冲突、过期信息不会冒充事实。
- 启用认知的 Agent 可显式提案、召回、采纳和应用 **Verified Procedural Macro（受验程序化宏）**。真实工具执行与应用结束时的检查形成反馈；重启补结算、不重放工具。Experience 没有自动开局索引，不是通用语义学习。
- 宿主通过 Governor 事务管理逻辑冷热层、等价证据归并、重要记忆保留、归档、恢复和撤销。原生 belief/negative/abstraction 创建及容量维护仍是宿主 SDK 操作，不是自动 Agent 写入。模型 Curator 和自主 Epoch 仍禁用。
- `EnableCognition` 显式启用认知，有界自动模型维护还需另选 `CognitionOptions.Auto`。V-D1 有意保留“单个已有消费者撤回/删除使共享经验不可用”，V-002/V-003 失败关闭限制也保留。**工程验证不证明长期自主学习收益**，效用仍为 `causal_benefit_unmeasured`。详见[能力/生产入口矩阵](docs/cognitive-core/capabilities.zh-CN.md)。

### 扩展接口

LumenCortex 支持 MCP Server、Skills，以及由宿主程序提供的 Go Plugin API。Plugin API 是扩展接口，不是面向公众的插件市场。

ACP 授权的客户端 MCP 工具与全局、受信任项目的 `mcp.yaml` 工具共存。输入 `/` 浏览已启用技能，用 `/<skill-id> [补充指令]` 读取并执行。在全局配置加入 `skills: {roots: ["~/.omp/agent/skills"]}` 可只读接入 OMP 技能。见 [ACP 会话](docs/agent-runtime.zh-CN.md)。

## 构建与运行 Go CLI

环境要求：

- Go 1.25 或更高版本。
- 使用 CGO 构建 SQLite 相关包时需要 C 工具链。

在 Core 仓库中执行：

```bash
export GOWORK=off CGO_ENABLED=1 GOFLAGS=
go build -o "$HOME/.local/bin/lcx" ./cmd/lcx
lcx --help
lcx version --json
go run ./cmd/lcx acp
go run ./cmd/lcx health
go run ./cmd/lcx sessions
go run ./cmd/lcx agent "检查当前仓库并修复失败的测试"
```

Agent 命令需要先配置 Go Provider / Model，见 [Go Provider 配置](docs/go-provider.zh-CN.md)。当前 CLI 自身将命令面标记为 preview；Core `main` 也尚未对应新的 SemVer Release。

原生 `/v1/responses` 选 `openai-responses`，Chat Completions 选 `openai-compatible`，Messages 选 `anthropic-messages`。主运行默认发送会话亲和头；Responses 自动附缓存键，Messages 默认标记五分钟前缀缓存，Chat 默认不增加请求体字段。详见[配置示例与关闭方式](docs/go-provider.zh-CN.md#提示词缓存与会话亲和)。

在 Paseo、Zed 或 ACP Bridge 中把外部 Agent 命令设为 `lcx`（或绝对路径）、参数设为 `["acp"]`。这是 [stdio ACP v1 服务](docs/agent-runtime.zh-CN.md#stdio-acp-服务)，不是交互式终端。`lcx -v` 和 `lcx --version` 只打印一行版本，`lcx version` 显示完整构建信息，都不打开工作区。`lcx provider check` 只校验配置，不发送模型请求。

**外部智能体。** 在受信任的工作区新建任务时可选择 **LumenCortex**、**OMP**、**Antigravity**、**OpenCode** 或自定义 ACP v1 引擎。同一会话固定使用所选引擎。`lcx harness opencode --probe` 只读取可选配置，不发送提示词；可换成 `omp`、`agy` 或自定义 ID。按返回的 ID 使用 `lcx harness omp --set ID=VALUE --context src -- "审查这次改动"`，通过 `lcx harness omp --session 会话ID -- "继续提问"` 续聊。新建时加 `--worktree` 可使用独立检出目录。首次登录可执行 `omp login`、`agy acp --login` 或 `opencode auth login`。绑定会话的 `--probe --session 会话ID` 只读；请在下一条消息上使用 `--set`。Desktop 最多复用空闲进程五分钟。若仍有未超时且不支持恢复或加载的驻留进程，关闭工作区须经确认。进程退出后需对端支持恢复或加载，且已确认的设置恢复成功，才能续聊。

可在**全局**配置中加入 `"harnesses": {"my-agent": {"label":"我的引擎","path":"/opt/bin/my-agent","args":["acp"],"loginCommand":"my-agent login","envPassthrough":["MY_AGENT_REGION"]}}` 注册引擎。自定义程序必须使用绝对路径。内置引擎也可覆盖配置。`args` 替换默认参数 `["acp"]`，`authMethod` 指定对端声明的鉴权 ID，`mcpServers` 显式指定允许转交的 MCP 服务名（默认不转交）。GUI 找不到工具时可设置 `execution.pathPrepend`。不要在参数或登录命令中放凭证。

外部智能体以当前用户身份执行，自行管理工具、上下文、权限和计费，不受 LCX 沙箱约束。LCX 不虚构原生内省视图，也无法代它执行原生预算限制，因此 `execution.budget` 有非零限制时拒绝启动。删除 LCX 会话不会删除外部应用的历史。详见 [ADR-0028](docs/adr/0028-external-acp-harnesses.zh-CN.md)。

**独立 CLI（macOS / Linux）。** 当前平台的 Core 发行包发布后，无需 Go 或 GitHub 令牌即可安装：

```sh
curl -fsSL https://raw.githubusercontent.com/edynasty/LumenCortex/main/scripts/install.sh | sh
```

将 `~/.local/bin` 加入 `PATH`，或设置 `LCX_INSTALL_DIR`。指定版本时，将末尾的 `| sh` 换成 `| sh -s -- --version vX.Y.Z`。安装和更新均直接访问公开发行地址，按 `SHA256SUMS` 校验通过后才解包。镜像同时提供二进制和校验文件，`LCX_RELEASE_URL` 只能指向可信的 HTTPS 仓库镜像。

运行 `lcx update --check [--json]` 比较版本，不下载二进制或写文件；再用 `lcx update` 安装。`--release` 强制使用发行包，`--version vX.Y.Z` 指定版本，`--release-url URL` 覆盖镜像地址。网络或校验失败不会转而执行源码构建。

没有匹配的发行包时，默认从 `LCX_SOURCE_DIR` 或当前 Core 工作树构建。请只在可信仓库中使用。`lcx update --source [目录]` 跳过 GitHub，仅显式加 `--pull` 才执行快进拉取。新二进制通过 `--version` 检查后才原子替换。加 `--restart-daemon` 可重启正在运行的默认守护进程；否则请手动重启并重连 ACP 客户端。签名应用内的守护进程随 Desktop 整体更新。

ACP 默认 `full`，**允许执行命令**。若要直接编辑工作区、执行命令前交互授权，设置 `LCX_ACP_DEFAULT_MODE=workspace`；只读探索用 `read-only`。在 `lumencortex.yaml` 声明[角色链](docs/go-provider.zh-CN.md#yaml角色链与加速档)，用 `/fast` 切换服务档位，`/debug` 管理受信任工作区的调试权限，`/review` 审查未提交改动。支持工具调用的视觉模型可接收贴图。`reasoning.persist: false` 停止保存供历史展示的可见思考，`LCX_ACP_THOUGHT_STREAM=0` 关闭实时推送。历史思考不回填模型输入。[YAML 示例](docs/configuration-example.md) 包括任务租约、`/compact`、存储与标题配置。参见[日常功能开关](docs/agent-runtime.zh-CN.md#日常功能开关)和[远程 MCP](docs/plugins-mcp-templates.zh-CN.md)。

## 开发与验证

正式生产验收使用 Go 测试和 Go Runtime 证据：

```bash
go test ./...
go vet ./...
```

Node.js 用于 Desktop 前端和 Mermaid 图表生成，运行 Core 无需安装。

## 文档

建议从[中文文档目录](docs/README.zh-CN.md)开始；[English documentation index](docs/README.md)。

常用文档：[Agent Runtime](docs/agent-runtime.zh-CN.md) · [Agent Hub](docs/agent-hub.zh-CN.md) · [DAP 调试](docs/dap-debugger.zh-CN.md) · [持久化 Eval](docs/persistent-eval.zh-CN.md) · [安全与信任](docs/security-and-trust.zh-CN.md) · [Cognitive Core](docs/cognitive-core/README.zh-CN.md)。

- [Cognitive Core 总览](docs/cognitive-core/README.zh-CN.md)
- [Cognitive Core 总体架构](docs/cognitive-core/architecture.zh-CN.md)
- [认知能力现状](docs/cognitive-core/capabilities.zh-CN.md)
- [记忆管理：短期、长期、压缩和保留](docs/cognitive-core/memory-lifecycle.zh-CN.md)
- [Cognitive Core 后续工作](docs/cognitive-core/roadmap.zh-CN.md)
- [Agent Harness 总览](docs/harness/README.zh-CN.md)
- [Agent Harness 能力清单](docs/harness/capabilities.zh-CN.md)
- [Agent Harness 后续改进方向](docs/harness/roadmap.zh-CN.md)

- [系统概览](docs/system-overview.md)
- [架构图](docs/architecture-diagrams.md)
- [Agent 执行流程](docs/execution-flow.md)
- [Agent Runtime](docs/agent-runtime.md)
- [Hashline 与 AST 编辑](docs/reports/harness-evolution-editing-20261110.md)
- [DAP 调试器](docs/dap-debugger.md)
- [持久化 Eval](docs/persistent-eval.md)
- [Agent Hub](docs/agent-hub.md)
- [Workflow Contract](docs/workflow-contract.md)
- [安全与信任边界](docs/security-and-trust.md)
- [验证证据](docs/validation.md)
- [独立 Agent 就绪度与已知差距](docs/standalone-readiness.md)
- [Go 生产 Runtime 与迁移历史](docs/go-runtime-migration.md)
- [Go Provider 配置](docs/go-provider.md)
- [Plugin 与 MCP 模板](docs/plugins-mcp-templates.md)
- [架构决策记录（中文）](docs/adr/README.zh-CN.md) · [English](docs/adr/README.md)
- [LumenCortex 实现原则](docs/implementation-principles.zh-CN.md) · [English](docs/implementation-principles.md)
- [实施与审查报告目录](docs/reports/README.zh-CN.md) · [English](docs/reports/README.md)

## 当前发布边界

- Core `main` 中的 Go Runtime 代码基线为 `208ad6b`；仓库最新已发布 Core Tag 仍是 `v0.1.4`。
- Desktop 仍固定依赖 Core `v0.1.4`；精确依赖升级和原生 Wails 验收尚未完成。
- 如果声明 Linux 支持，仍需完成 Linux DAP、cgroup 和 UID Broker 主机/VM 验收。
- 扩展 Cognitive Core 候选尚未进入当前 `main`，见 [Cognitive Core 状态](docs/cognitive-core/README.md)。
- Harness Evolution 后续工作和 Desktop 验收必须按准确分支、Core Tag 和 Desktop 依赖判断，见 [Harness 状态](docs/harness/README.md)。
- 不宣称已提供 Vision/Browser 自动化、本地 Session 任意 Shell 变更的全流程回滚，或生产级自主认知治理。

## License

MIT
