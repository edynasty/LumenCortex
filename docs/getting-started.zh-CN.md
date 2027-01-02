# 5 分钟快速开始

[English](getting-started.md) | **简体中文**

本指南带你从零完成一次可核验的 `lcx` 任务运行——覆盖独立 CLI、ACP 编辑器连接、外部 ACP 引擎调度，以及 macOS 原生 Wails Desktop 工作台。

> [!IMPORTANT]
> **Go 是唯一正式生产运行时。** `cmd/lcx` 是独立 CLI、stdio ACP v1 服务端以及支撑 Desktop 的受管 UDS 守护进程（`DT-08`，`0 coreCalls`）的统一入口。

---

## 1. 安装或本地编译 `lcx`

### 方式 A — 独立发行版一键安装（macOS / Linux）

无需本地安装 Go 或配置 GitHub Token，安装脚本会在解包前自动校验 `SHA256SUMS`：

```sh
curl -fsSL https://raw.githubusercontent.com/edynasty/LumenCortex/main/scripts/install.sh | sh
```

请确保 `~/.local/bin` 已加入 `PATH`（或通过 `LCX_INSTALL_DIR` 指定目录）。如需固定版本可追加 `| sh -s -- --version v0.4.1`，后续检查与升级只需执行：

```sh
lcx update --check --json
lcx update
```

### 方式 B — 从单一仓库源码构建（`main`）

前置要求：**Go 1.25+** 与 C 工具链（用于启用 CGO 的 SQLite WAL，刻意不依赖 `fts5`）。

```bash
export GOWORK=off CGO_ENABLED=1 GOFLAGS=
go build -o "$HOME/.local/bin/lcx" ./cmd/lcx
lcx version --json
```

---

## 2. 配置模型 Provider 与角色回退链

创建全局配置文件 `~/.config/lumencortex/lumencortex.yaml`（密钥请存放在环境变量或凭据库中，切勿明文写入 YAML）：

```yaml
providers:
  public:
    package: openai-responses # 可选 anthropic-messages | openai-compatible
    settings:
      baseURL: https://api.openai.com/v1
      apiKey: "{env:OPENAI_API_KEY}"
    models:
      primary:
        modelID: gpt-5
        limit: {context: 128000, output: 16384}
      small:
        modelID: gpt-5-mini

roles:
  default: [public/primary:medium, public/small:low]
  plan: public/primary:medium
  task: public/primary
  slow: public/primary:high
  smol: public/small:low

agents:
  reviewer: {model: "@slow"}

reasoning: {persist: true}
storage: {mode: central}
```

在不发起计费模型请求的前提下验证配置与环境健康度：

```bash
lcx provider check
lcx health
```

> [!TIP]
> **提示词缓存与展示思考隔离**：`openai-responses` 默认发送确定性会话缓存键，`anthropic-messages` 默认标记 5 分钟前缀缓存（可通过 `promptCache: "off"` 关闭）。开启 `reasoning.persist: true` 时，已采纳回答的可见思考摘要仅写入 `session_messages.reasoning_text` 供历史检视，绝不回填后续模型请求、压缩、子代理交接或崩溃恢复。

---

## 3. 运行第一个工程任务

### 直接通过 CLI 执行

```bash
lcx agent "检查当前仓库并总结模块职责边界"
lcx sessions
lcx cognition status
```

- `lcx agent` 与 `lcx resume` 默认在工作区数据库中持久启用 Cognitive Core（`cognition_*` 图谱表）。若希望新数据库保持纯非认知工具目录，可在首次创建时传入 `LCX_COGNITION=0`。
- 语义候选维护为显式可选步骤：运行 `lcx cognition maintain` 或设置 `LCX_COGNITION_AUTO=1` 执行单次运行后同步维护。

### 接入 ACP v1 客户端（`Paseo`、`Zed` 或 ACP 桥接器）

将外部 Agent 命令配置为 `lcx`，参数设为 `["acp"]`：

```bash
LCX_ACP_DEFAULT_MODE=workspace lcx acp
```

- 权限模式：默认全命令访问；设为 `workspace` 允许直接编辑工作区并在执行命令时交互审批；设为 `read-only` 仅供只读探索。
- 会话内斜杠命令：`/fast`（切换服务档位）、`/review`（审查未提交变更）、`/compact`（执行有界上下文压缩）、`/debug`（受信任调试器访问），或输入 `/<skill-id>` 调用已发现的技能。

### 调度外部 ACP 引擎（`omp`、`agy`、`opencode`）

在受信任工作区中探测或直接调度外部 ACP v1 引擎，并可通过 `--worktree` 创建隔离检出：

```bash
lcx harness opencode --probe
lcx harness omp --worktree -- "审查当前暂存的数据库迁移改动"
```

外部引擎的进程边界、权限与计费隔离规则详见 [ADR-0028：外部 ACP 引擎集成](adr/0028-external-acp-harnesses.zh-CN.md)。

---

## 4. 构建并启动 LumenCortex Desktop（macOS）

`desktop/` 是基于 Wails v2 + React/TypeScript 的原生桌面工作台，严格通过外部托管的 `lcx` UDS 守护进程与 Core 通信（`Host API 1.25`，`0 coreCalls`）。

前置要求：Go 1.25+、Node.js 24+、Wails CLI `v2.16.0+`（`go install github.com/wailsapp/wails/v2/cmd/wails@v2.16.0`）与 Xcode Command Line Tools。

```bash
cd desktop
scripts/build-macos.sh
open "build/local/LumenCortex Desktop.app"
```

`scripts/build-macos.sh` 会按本机架构构建并运行 `scripts/verify-macos-bundle.sh`（校验 Mach-O 架构、`CFBundleExecutable` 与 ad-hoc 签名完整性），校验通过后才会晋升至 `build/local/`。

---

## 5. 下一步阅读路线

1. **建立心智模型与执行流全局观**：[架构图集](architecture/architecture-diagrams.zh-CN.md) → [系统总体介绍](architecture/system-overview.zh-CN.md) → [Agent 执行流程](architecture/execution-flow.zh-CN.md)。
2. **调优模型、MCP 与信任边界**：[Go Provider 与角色链](reference/go-provider.zh-CN.md) → [受测 YAML 配置示例](configuration-example.md) → [Plugin 与 MCP 模板](reference/plugins-mcp-templates.zh-CN.md) → [安全、信任与隔离](reference/security-and-trust.zh-CN.md)。
3. **查阅核心契约与实证边界**：[Workflow Contract](reference/workflow-contract.zh-CN.md) → [数据模型（`0001`–`0056`）](reference/data-model.zh-CN.md) → [Go 运行时源码与测试证据索引（EN）](operations/go-runtime-evidence.md) → [独立运行就绪度与限制](operations/standalone-readiness.zh-CN.md)。
