# 脱敏项目聊天记录归档

English: [README.md](README.md)

本目录存放 LumenCortex 开发期间（`2026-10` 至 `2027-01`）跨 OMP、Antigravity 与 Paseo 智能体的脱敏对话归档。归档保留工程推演、架构讨论、审查结论与用户指令，便于后续追溯与语料筛选。

## 范围与分卷

- **来源**：214 个 OMP 会话、177 个关联 LumenCortex 工作区的 Antigravity 会话，以及 26 个非 OMP/AGY 的 Paseo 智能体时间线（共 `417` 个会话、`132,246` 轮；已排除空会话、其他工作区会话及执行本次归档的当前会话）。
- **索引**：[`index.jsonl`](index.jsonl) 记录每个 `session_id` 的来源、月份、时间范围与轮次数。

| 文件 | 来源 | 月份 | 轮次 | 约计体积 |
|---|---|---|---:|---:|
| `omp-2026-10.jsonl` | OMP | `2026-10` | 15,331 | 4.6 MiB |
| `omp-2026-11.jsonl` | OMP | `2026-11` | 55,379 | 13.8 MiB |
| `omp-2026-12.jsonl` | OMP | `2026-12` | 39,632 | 13.8 MiB |
| `agy-2026-11.jsonl` | Antigravity | `2026-11` | 438 | 0.2 MiB |
| `agy-2026-12.jsonl` | Antigravity | `2026-12` | 20,003 | 7.6 MiB |
| `agy-2027-01.jsonl` | Antigravity | `2027-01` | 517 | 0.7 MiB |
| `paseo-other-2026-12.jsonl` | Paseo（`devin-acp`/`codex`/`lumencortex`） | `2026-12` | 946 | 1.0 MiB |

## JSONL 记录格式

每行为一条 UTF-8 JSON 记录：

```json
{"session_id": "omp-...", "source": "omp|antigravity|paseo", "ts": "2026-12-31T16:37:16Z", "turn": 1, "role": "user|assistant", "text": "...", "tools": ["read_file"]}
```

- `tools` 为可选字段，仅保留调用的工具名称。
- `paseo` 记录额外包含 `provider` 字段，以区分 `devin-acp`、`devin`、`codex` 与 `lumencortex`。

## 隐私、瘦身与脱敏保证

所有归档文件均通过自动 JSON 校验与零泄漏正则审计（`audit_issues_count: 0`）：

- **已剔除**：工具原始返回（`toolResult`）、文件读取大段内容、base64 图片/二进制串、`<SYSTEM_MESSAGE>` / `<CONTEXT_SUMMARY>` / `<USER_SETTINGS_CHANGE>` 框架样板，以及**全部隐藏推理 / `thinking` / `thoughtSignature` / `Echo` 字段**。超过 `32,768` 字符的单轮文本按上限截断。
- **已脱敏**：API Key（`sk-`/`rk-`/`pk-`）、Git/OAuth/JWT/AWS/Slack Token、PEM 私钥、`Authorization`/`Bearer`/`Cookie`/密码键值、URL 基本认证、私有代理/控制面域名（`<REDACTED_ENDPOINT>`）、本地 profile/tunnel ID、本地绝对路径（`<WORKSPACE_ROOT>`、`<USER_HOME>`）、本地用户名与主机名（`<REDACTED_USER>`、`<LOCAL_HOST>`）、个人邮箱（`<REDACTED_EMAIL>`）以及私网/Tailscale IPv4（`<REDACTED_PRIVATE_IP>`、`<REDACTED_IP>`）。

说明：本目录仅为历史工程对话归档，不构成规范性设计规格或可直接用于 SFT/DPO 训练的数据集。精编因果推理语料请见 [`docs/design-reasoning/`](../design-reasoning/README.zh-CN.md)，正式架构决策请见 [ADR 目录](../adr/README.zh-CN.md)。
