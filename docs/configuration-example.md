# YAML configuration example / YAML 配置示例

Keep one file per directory: `lumencortex.yaml`, `lumencortex.yml` or legacy `lumencortex.json`. The same rule applies to `mcp.yaml`, `mcp.yml` and `mcp.json`. Use the global directory for machine limits, process environment and additional skill roots. Store credentials in the environment or secret store, not YAML.

每个目录只放一份主配置和一份 MCP 配置。以下为全局示例，工作区信任须在全局文件中单独声明。模型目录键是本地别名，`modelID` 才是上游标识；请按实际服务设置窗口、价格和端点。

```yaml
providers:
  public:
    package: openai-responses
    settings:
      baseURL: https://api.openai.com/v1
      apiKey: "{env:OPENAI_API_KEY}"
      serviceTier: none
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
  security-reviewer: {enabled: false}
skills:
  roots: [~/.claude/skills, ~/.omp/agent/skills]
  disabled: []
features:
  notebooks: auto
  dap: off
  mcpDirect: false
  moveLight: false
execution:
  pathPrepend: [/opt/homebrew/bin]
  env: {LANG: en_US.UTF-8}
  softTimeoutSeconds: 60
  leaseSeconds: 3600
  watchdog: {enabled: true, maxRenewals: 4, timeoutSeconds: 15}
compaction:
  thresholdPercent: 85
  modelThresholds: {"public/*": 85, public/small: 80}
  keepRecentTokens: 64000
  methodOrder: [shake, remote, summary, trim]
  model: "@smol"
reasoning: {persist: true}
storage: {mode: central}
title: {enabled: true, model: "@smol", icons: none}
```

By default, the model uses `select_mcp` to find tools on any MCP server, including single-tool servers and approved ACP client servers. Up to six matches appear as native tools on the next request and remain available until replaced in that run. Set `features.mcpDirect: true` globally or in a trusted workspace to expose all permitted tools immediately. A trusted workspace can set it to `false` to override a global `true`. An explicit tool allowlist always exposes only the permitted MCP tools it names directly. Neither setting bypasses approval.

默认情况下，模型通过 `select_mcp` 按需查找 MCP 工具，只有一个工具的服务器和已获批准的 ACP 客户端服务器也不例外。下一次请求最多提供六个匹配的原生工具，在本次运行中持续可用，直到被新的选择替换。在全局或受信任的工作区配置中将 `features.mcpDirect` 设为 `true`，可立即提供所有获准的 MCP 工具。受信任的工作区可设为 `false` 以覆盖全局的 `true`。如有显式工具白名单，则始终只直接提供其中点名且获准的 MCP 工具。这些设置均不会绕过审批。

`features.moveLight` is off by default pending controlled benchmarks. Set it to `true` globally or in a trusted workspace to recall brief cues from the same session’s evicted history. Changed files are marked `stale`. For one `lcx agent` or `lcx resume` invocation, `LCX_MOVE_LIGHT=1` or `LCX_MOVE_LIGHT=0` overrides the file setting.

`features.moveLight` 默认关闭，待受控基准评估后再决定是否默认启用。在全局或受信任的工作区配置中设为 `true`，即可从当前会话已移出上下文的历史中召回简短线索。已变更的文件会标注为 `stale`。运行 `lcx agent` 或 `lcx resume` 时，可用 `LCX_MOVE_LIGHT=1` 或 `LCX_MOVE_LIGHT=0` 临时覆盖文件设置。

A role reference starts with `@` and must be quoted in YAML. Concrete candidates use exactly one slash. To opt out of model-assisted maintenance, remove `summary` from `methodOrder` and disable `title.enabled`. The job watchdog runs locally. Changing `storage.mode` selects a location; it does not copy databases.

`@` 开头的角色引用要加引号。只需本地维护时可移除 `summary`，并关闭 `title.enabled`。作业看门狗在本地运行。切换存储位置不搬迁数据库。更多说明：[运行时](reference/agent-runtime.zh-CN.md) · [模型](reference/go-provider.zh-CN.md) · [技能与 MCP](reference/plugins-mcp-templates.zh-CN.md)。
