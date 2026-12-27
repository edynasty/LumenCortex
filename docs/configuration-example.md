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

`features.moveLight` is off by default pending controlled benchmarks. Set it to `true` globally or in a trusted workspace to recall brief cues from the same session’s evicted history. Changed files are marked `stale`. For one `lcx-go agent` or `lcx-go resume` invocation, `LCX_MOVE_LIGHT=1` or `LCX_MOVE_LIGHT=0` overrides the file setting.

`features.moveLight` 默认关闭，待受控基准评估后再决定是否默认启用。在全局或受信任的工作区配置中设为 `true`，即可从当前会话已移出上下文的历史中召回简短线索。已变更的文件会标注为 `stale`。运行 `lcx-go agent` 或 `lcx-go resume` 时，可用 `LCX_MOVE_LIGHT=1` 或 `LCX_MOVE_LIGHT=0` 临时覆盖文件设置。

A role reference starts with `@` and must be quoted in YAML. Concrete candidates use exactly one slash. To opt out of model-assisted maintenance, remove `summary` from `methodOrder` and disable `title.enabled`. The job watchdog runs locally. Changing `storage.mode` selects a location; it does not copy databases.

`@` 开头的角色引用要加引号。只需本地维护时可移除 `summary`，并关闭 `title.enabled`。作业看门狗在本地运行。切换存储位置不搬迁数据库。更多说明：[运行时](agent-runtime.zh-CN.md) · [模型](go-provider.zh-CN.md) · [技能与 MCP](plugins-mcp-templates.zh-CN.md)。
