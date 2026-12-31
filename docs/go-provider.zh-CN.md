# Go Provider 配置与重试

Provider 负责把 Core 的模型请求发送到指定模型服务，并把响应转换为统一格式。

## 配置

Core 支持官方 Provider 和 OpenAI 兼容接口。具体 Provider、模型名、Base URL 和 API Key 由 Host 配置。

密钥应通过环境变量或安全配置提供，不应写入仓库或日志。

`lcx agent` 和 `resume` 默认独立运行。`features.subagents` 可启用受监督的只读探索，`LCX_SUBAGENTS=0` 或 `1` 可为本次调用覆写。按权限使用 `spawn_subagent`、`wait_subagent`、`list_subagents`、`resume_subagent`。父任务退出会等待所属子任务收尾，CLI 仍返回父任务的 JSON 结果，不接管 Agent 定时任务，也不启用隔离写任务。**预算按每次运行独立计算**：子任务继承限制，父任务 `spend` 不含子任务。需要统一的硬性总额上限时请保持关闭。

### 提示词缓存与会话亲和

`providers.<id>.settings.promptCache` 设默认策略，`models.<key>.promptCache` 单独覆盖；留空继承。只有受信任工作区能覆盖 Provider 设置。`off` 关闭自动头和缓存参数，不删除显式请求头，也无法禁用上游透明缓存。同一会话续接沿用同一个不含原始会话 ID 的键。用户自定义同名头不区分大小写，始终优先。

| 协议 | 主请求默认行为 | 其他可选策略 |
|---|---|---|
| `anthropic-messages` | `X-Claude-Code-Session-Id` 和 `X-Session-ID`；`5m` 在固定工具末尾（可替换的 MCP 页之前）、系统末尾及最近两条 user（含工具结果）末尾标记 ephemeral | `1h` 请求一小时缓存，可能额外计费；`off` |
| `openai-compatible` | `X-Session-ID` 和 `session_id`，不增加请求体字段 | `5m` 发送 `prompt_cache_key`；`24h` 额外发送 `prompt_cache_retention: "24h"`；`off` |
| `openai-responses` | 同上两种请求头，默认发送 `prompt_cache_key` | `5m` 表示标准内存保留，`24h` 请求延长保留；`off` |

实际时长、命中和计费取决于上游。设有硬性美元预算但缓存读写价格不全时，自动缓存和会话亲和均关闭。独立验证请求也不启用。上游 HTTP 400 明确拒绝已发送的缓存参数时，当前步骤重新申请一次请求额度。仅拒绝延长保留时，保留 OpenAI 标准键或 Anthropic 默认 `5m` 标记；拒绝缓存键或标记时，本次运行在该路由移除请求体中的缓存字段，仍沿用原来的匿名会话亲和头。无关错误不触发降级。请直接配置最终地址，模型请求不跟随重定向。

### 原生 OpenAI Responses

```json
{
  "roles": {"default": "native/coder"},
  "providers": {
    "native": {
      "package": "openai-responses",
      "settings": {"baseURL": "https://api.openai.com/v1", "apiKey": "{env:OPENAI_API_KEY}"},
      "models": {
        "coder": {"modelID": "gpt-5", "reasoning": {"efforts": ["low", "medium", "high"]}}
      }
    }
  }
}
```

按上游实际支持情况填写模型 ID、上下文、输出、模态及档位。`baseURL` 以 `/v1` 结尾时追加 `/responses`，否则追加 `/v1/responses`；发现模型用同级 `/models`，显式 `endpoint` 优先。固定 `store: false`。系统消息按原顺序映射到 developer；图片用 `input_image`，调用与工具结果用 `call_id` 配对。未指定档位不发送 `reasoning`。`reasoning-object`（默认）和 `reasoning-effort` 均编码为 `reasoning.effort`；可声明 `none`、`minimal`、`low`、`medium`、`high`、`xhigh`、`max` 中受支持的档位。

SSE 正文与思考增量分离。`input_tokens` 已含 `input_tokens_details.cached_tokens`，`output_tokens` 已含 `output_tokens_details.reasoning_tokens`，分项不重复相加。`max_output_tokens` 截断时不得执行未完成的工具批次。推理项仅在同模型同轮工具续接时从内存回传；完整推理项、签名和密文不存储、不记日志；仅流式可见摘要文本可以单独保存供历史展示。

### YAML、角色链与加速档

在全局配置目录或工作区根目录使用 `lumencortex.yaml`、`.yml` 或旧 `.json`；同目录不要混用 YAML 和 JSON。MCP 文件同理。保存会核对原始字节摘要，保留 YAML 注释和块样式，以 0600 原子替换。旧 JSON 的主模型、备选与选中路由在内存中兼容，不要求改写原文件。

```yaml
providers:
  native:
    package: openai-responses
    settings:
      baseURL: https://api.openai.com/v1
      apiKey: "{env:OPENAI_API_KEY}"
      serviceTier: default
    models:
      coder: {modelID: gpt-5}
      quick: {modelID: gpt-5-mini}
roles:
  default: [native/coder:high, native/quick:low]
  smol: native/quick:low
  slow: native/coder:high
agents:
  reviewer: {model: "@slow", serviceTier: priority}
```

角色值是 `provider/model[:effort]` 或按序候选数组，引用目录键而非上游 ID。缺少 default 时按引用名排序选首个支持工具的模型，其他缺省角色继承 default。YAML 的 `@角色` 须加引号。可用性故障或窗口不足时按候选顺序切换；成功应答的备选在本轮工具链内优先，不改会话主选。ACP 或 UI 手选具体模型后只重试该模型。已知家族补齐缺省窗口、输出、模态与推理档位；显式配置优先。未知模型缺省为 128000 上下文、16384 输出。

服务档按 ACP `service_tier` / `/fast`、Agent、模型、Provider 依次取首个非空值；`none` 不发字段。OpenAI 支持 auto、default、flex、scale、priority、ultrafast；Anthropic 仅将 priority 映射为 `speed: fast` 和 Fast beta 请求头。跨协议备选忽略不支持的覆盖档。硬费用预算禁用非标准计价档。上游明确以 400 拒绝时按请求准入和计量规则剥离后重发。非标准档不按标准单价记为已知费用。

拒绝记录绑定实际服务路由和参数，而非只看模型别名。`Model.WireRouteDigest` 区分提供商协议、归一化目的地址和实际上送的模型名，恢复契约不存地址原文。各服务档、延长保留和缓存键分别判断。换路由可以恢复参数，但不能清除退避或补充恢复配额。旧版契约仍可读取。

## 图片输入

在可接收图片、支持工具调用的模型上设置 `"modalities": {"input": ["text", "image"]}`。未设置则只收文本。含图片的请求跳过纯文本主模型，按候选顺序选择支持图片的模型。没有可用候选时明确报错，不会丢弃图片或把图片交给纯文本模型。该限制也覆盖当前窗口内的历史图片。

进程内调用可在 `SessionOptions` 或 `AgentOptions` 中传 `[]protocol.Image`（`MIMEType` 和不含 URL 前缀的 Base64 `Data`）。支持 PNG、JPEG、WebP、GIF，每条消息最多 4 张，单张解码后不超过 10 MiB。运行时校验格式并按尺寸估算图片 Token，不把 Base64 当正文计费。OpenAI 兼容接口用 `image_url` 数据 URL，Anthropic Messages 用 Base64 `image` 块；纯文本编码不变。图片属于用户输入，随转录消息保存，模型的临时思考不保存。

已授权的 `read_file` 按内容而非后缀识别 PNG、JPEG、GIF、WebP（单图 10 MiB，批量源文件总量仍限 4 MiB）。回执含路径、`mediaType`、`width`、`height` 和 `bytes`。行范围、修订号和锚点仅适用于文本。顶层读取成功且当前模型支持图片时，可在整组工具共享的 4 张图片和结果预算内附图。纯文本模型、嵌套求值或名额用尽时只返回元数据。只有 `read_file` 和原生 MCP 调用可以提供工具图片。与用户附件不同，这些像素只在当次运行中使用，不写入转录文本、钩子、诊断或冷恢复。

## 重试原则

可用性重试用于连接中断、限流或暂时性服务错误。另有一种独立的有界重发：主模型正常结束但既无可见正文也无工具调用时，同一步内所有候选模型共享一次重发机会，不消耗可用性恢复额度。长度截断、明确拒绝或身份冲突不触发空包重发。详见[运行时契约](agent-runtime.zh-CN.md)。

顶层回合完成或中断后，显式新输入开启新恢复额度，保留未过期的冷却时间和已拒绝的模型选项。仅切换模型、无新输入的恢复和子代理恢复仍受原共享额度约束。

ACP 输入、`read_file` 与 MCP 附图在长边不超过 1568 像素且不超过 500 KiB 时保留原编码。超出尺寸则等比缩小；透明图保留 PNG，不透明图以 500 KiB 为目标转 JPEG，不因最低质量仍超过目标就丢图。带图失败事件隐藏上游详情，保留 HTTP 状态和分类，`failure` 区分本地 `idle`、`request` 和上游 `timeout`。

以下情况不能盲目重试：

- 请求参数错误；
- 权限拒绝；
- 模型明确拒绝；
- 内容过滤；
- 已经执行过的非幂等工具调用。

Provider 请求重试发生在同一个执行 Step 内，不额外增加 Agent Step。重试等待必须响应取消和 Deadline。

## 流式响应

可选的 `ProviderRequest.OnDelta` 同步接收 SSE 正文与思考片段。使用实时回调时，OpenAI 兼容接口的前导思考标签一律按私有内容处理，包括最终回答。Anthropic 签名和脱敏思考块不作为正文展示。循环单独通知重置和提交，以提交的可见回复为准。回调不序列化。`reasoning.persist: false` 关闭已接纳回复的可见思考展示列写入。后续请求、压缩交接和恢复均不读取该展示列。

原始 `reasoning_content` 和私有思考标签仅实时透传，即使关闭回显也不保存。展示列只保留已接纳的公开思考文本（如公开摘要），上限 64 KiB，不切断 UTF-8 字符。

开启 `echo: reasoning_content` 时，Chat 在同一轮工具调用中按原始字节回传推理内容。新用户轮次开始后不再回传上一轮内容；工具结果和运行时通知不切断回显。DeepSeek 同时返回原生字段和正文开头的思考标签时，以原生字段为准。回显只保留在内存中，不写入会话历史。

OpenAI 兼容接口的 `timeoutSeconds` 限制单次 HTTP 请求总时长，`idleTimeoutSeconds` 默认 120 秒。等待响应头期间已有静默计时；收到响应头和每次读到响应字节时重置，包括仅有推理内容的数据。它不是首个可见 Token 的总时限。结束信号之后改用独立的有限排空计时。等待响应头超时不能证明请求未送达：适配器不自行重发，运行时记录用量不确定，按可用性恢复额度和硬性预算决定是否继续。宿主取消仍按取消处理。

只有收到 Provider 明确的结束标志，才认为响应完整。流中途断开或包含错误事件时，不能执行尚未完整接收的工具调用。

如果模型响应因输出长度限制而截断，需要按实际完成状态处理，不能把不完整文本当作最终答案。

## 用量与边界

记录 Token、请求次数和可用的成本信息。不同 Provider 的用量字段可能不同，缺失数据不能伪造为精确值。

Provider 成功返回不代表模型结论正确；语义检查和工具验证仍由其他机制负责。
