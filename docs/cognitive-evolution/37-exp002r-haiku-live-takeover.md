# 37 — EXP-002-R Haiku 实施接管：Usage 修复、SYS-01 在线入口与一次性 Owner 决策包

状态：`SYS-01 = IMPLEMENTED_OFFLINE_VERIFIED`；在线执行等待本文件 §5 的 Owner 授权。Gate A 冻结结论不变，不重新审核 ECA 或 Stage 1 科学协议。

## 1. Haiku Preflight 首笔失败原因与修复

| 事实（回执 `~/.lumen-exp002r-haiku-preflight/43d830a8…/1-result.json`） | 值 |
|---|---|
| HTTP / 报告模型 | 200 / `combo/claude-haiku-5-5`（与批准别名一致） |
| 核心计量 | input 493，output 55，cache_read 0，cache_creation 0：四项均为合法非负整数 |
| 判定 | `USAGE_MISSING_OR_INVALID`；第二笔未发送；旧版本未落盘具体故障码 |

**原因（推断，原始响应体按设计未保留）：** 旧校验器对四个计量字段以外的任意 Usage 键一律拒绝。经同一网关的 OMP 会话 Usage 实际包含 `cache_creation`、`service_tier`、`inference_geo`、`speed`、`output_tokens_details`；Sub2API `apicompat.AnthropicUsage` 与 Anthropic SDK 均定义这些字段。合法扩展字段因此拒绝了整个 Usage。

**修复（`haiku_preflight_wire.go` `haikuUsageStrict`）：**

- 四个计量桶：input/output/cache_read/cache_creation 必须全部存在且为非负整数（复审后收紧：Preflight 与 Stage 1 同一规则，PASS 即证明 Stage 1 计量兼容；停机回执中缺失的桶记为未知，不填 0）。
- `cache_creation`：仅允许 `ephemeral_5m_input_tokens`/`ephemeral_1h_input_tokens`，必须求和等于 `cache_creation_input_tokens`；`ephemeral_1h` 非零 → `CACHE_WRITE_1H_UNPRICED` 停机（请求从不申请 1h 缓存，本地费率按 5m 计价）。
- `output_tokens_details`：仅允许 `thinking_tokens`（output 的子集，`≤ output_tokens`，不重复计数）；其他键视为未计量维度 → 停机。
- `server_tool_use`：本客户端不提供服务器工具，任何非零计数=未计量支出 → 停机。
- `service_tier`/`inference_geo`/`speed` 及未知字符串/布尔/null：标签，忽略。
- 未知数值/对象/数组：可能是未计量维度 → `UNKNOWN_USAGE_COUNTER` 停机。
- 新增：请求显式关闭 thinking；Usage 报告 `thinking_tokens > 0` → `THINKING_NOT_DISABLED`（Preflight）/`HAIKU_THINKING_NOT_DISABLED`（Stage 1）停机并锁定预留。
- 停机回执记录排序后的固定故障码，不记录响应中的字段名或值。

## 2. 历史首笔扣费：待对账，不阻塞

授权 `haiku-one-shot-8111f91a…` 已消费，永不复用。首笔实际扣费未知，登记为 `PENDING_RECONCILIATION`，保留原始回执与 `$0.10` 本地锁定预留；该笔不进入 Stage 1 统计或预算。对账来源只能是 Sub2API/上游账单记录（按 request id `exp002r-haiku-43d830a8fd7d5c798f0045aef450d5ab-1` 和时间 `2026-12-04T12:02:16Z` 定位）。

## 3. SYS-01 在线入口（实施）

| 组件 | 内容 |
|---|---|
| `stage1_haiku.go` `newStage1HaikuLiveProxy` | 仅接受 `https://<host>/v1/messages`；系统根证书+主机名认证 TLS；拒绝 userinfo、query、fragment、`:18080`、其他路径；拨号只允许批准主机；每次预留一条新连接，禁止重定向、压缩协商、环境代理、自动重试 |
| 同上 `openStage1HaikuProxy` | 夹具与在线共用同一份请求翻译、计量、结算与停机规则；凭据只在内存，作为 `X-Api-Key` 发送并用于回显检测，绝不落盘 |
| 提示缓存 | 每个请求在最后一个块放一个 `cache_control: ephemeral` 断点；预分叉与三臂同一规则，只改变计费桶，不改变模型所见 Token；98% 为优化目标，非门禁 |
| `stage1_haiku_live.go` `RunHaikuStage1` | 一次性 Owner approval（`~/.lumen-exp002r-haiku-stage1/approval.json`，目录 0700、文件 0600）必须绑定：执行程序 SHA-256、端点、模型、任务仓 `MANIFEST.sha256` 摘要、所依赖 Preflight 授权 ID、≤24h 窗口、Token 上限、本地 USD 预留上限与最坏单价（输入 ≥ $0.625/1M 缓存写入价、输出 ≥ $2.5/1M）。端点格式在认领前校验。依赖的 Preflight 必须为 `PROTOCOL_PASS`，且其 claim 中批准的端点与模型必须与 Stage 1 相同。认领在读取凭据前持久化；任何结果都不能复用；授权到期即取消运行 |
| 内容故障 | HTTP 200、模型正确、Usage 合法但内容不可回放（空/空白终止文本、工具参数不合 schema、tool_use 后接文本、`max_tokens` 带工具调用、`refusal` 等非常规 stop_reason）→ 结算该笔 Usage，仅该臂记 `provider_failure`，不全局停机。thinking/私有块/未知块类型、Usage/模型/凭据/HTTP 故障仍全局停机 |
| 温度 | Haiku Stage 1 与 Preflight 共用统一构造器 `marshalHaikuMessagesRequest`，**均省略 `temperature`**（使用模型默认值，满足 Sub2API `validateClaude55Request`）；报告 `modelConfig` 与 `ForkSnapshot` 哈希同步编码 `temperatureOmitted:true` / `temperatureMode:"provider_default_omitted"`，绝不声称 `temperature:0`；若调用方注入 `temperature` 则 `HAIKU_TEMPERATURE_NOT_SUPPORTED` 失败关闭 |
| CLI | `exp002r-haiku-preflight stage1-describe <corpus>` 输出需绑定的值；`stage1-run <corpus>` 执行。同一二进制承载 Preflight 与 Stage 1，单一 SHA-256 |
| 不变 | `NewAdmissionProxy` 仍拒绝任意真实上游；`StageBudgetSpec.AllowPaidNetwork` 通用开关仍拒绝；`exp002r-runner -mode=live` 仍拒绝；Stage 1 恢复禁用；分叉定义、任务仓、ITT、三臂与 Verifier 不变 |

报告：在线运行 `providerMode=live_haiku_messages_owner_approved`、`allowPaidNetwork=true`、`referenceFixtureDriven=false`、`actualCostStatus=UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`、`supplierBillCapVerified=false`、`statisticalClaimAllowed=false`。

## 4. 验证（实施者自验）

见 §6 运行记录。夹具覆盖：20 题完整执行、分叉三臂、Usage 扩展字段接受、未知计数器/超报/thinking 计费/429/500/重定向/模型失配停机且不重放、在线入口端点拒绝矩阵、非信任证书零命中、approval 九类失配与缺少 Preflight PASS 均在读取凭据和拨号前拒绝、一次运行后再次运行 `STAGE1_AUTHORIZATION_ALREADY_CLAIMED` 且零新增请求、凭据不出现在任何落盘文件。

## 5. Owner 一次性决策包

| 编号 | 决策 | 推荐值 |
|---|---|---|
| A | 新 Haiku Preflight（新授权 ID，旧授权不复用） | 最多 2 笔串行合成请求；本地预留每笔 $0.10、合计 $0.20；30 分钟窗口；端点 `https://ai.edynasty.asia/v1/messages`；模型 `combo/claude-haiku-5-5`；thinking 关闭；零重试/fallback |
| B | Stage 1 20 题试点（仅在 A 为 `PROTOCOL_PASS` 后自动开始） | 冻结 `S1-01`–`S1-20` 一次；客户端请求 ≤1,100（预分叉 ≤10/题，每臂 ≤15，≤3 臂）；Token 上限 12M、每分支 120k；本地 USD 预留上限 $15，按最坏单价输入 $1.0/1M、输出 $5.0/1M（Haiku 目录价约 2 倍，故按目录价实际 ≤约 $7.5 即停）；24h 窗口；串行；单次 approval |
| C | 凭据 | 复用 OMP `local-anthropic` 现有 Key，仅以进程环境变量 `SUB2API_API_KEY` 注入，不打印、不落盘、不改 Key/渠道/额度 |
| D | 风险声明 | 本地预留不是供应商账单硬上限（`LOCAL_RESERVE_NOT_SUPPLIER_CAP`）；实际扣费以 Sub2API 账单对账；网关内部路由/重试不可由客户端证明，如实记录。Preflight 不覆盖 Stage 1 新增的 `temperature:0` 与 `cache_control` 字段；若网关拒绝，首笔 Stage 1 请求即非 200 全局停机（最多锁定 1 笔预留） |

**预期花费（估算，非上限）：** Mock 参照 246 请求 / 29.4 万 Token；真实 Haiku 轨迹可能更长。按 300–600 请求、平均 6–10k 输入 Token、缓存命中 50–80% 估算 $1–4。

**停止条件：** 任何 Usage 缺失/非法/超报、thinking 计费、HTTP 非 200、模型失配、持久化失败 → 全局停机、锁定预留、不重放；未运行任务与臂逐一登记原因。

## 6. 运行记录

- 实施者自验（基线 `abdcbc7d` + 本次修改）：`gofmt -l internal/cogevo/` 无输出；`go vet ./internal/cogevo/...` exit 0；`go test -race -count=1 ./internal/cogevo/exp002r/ ./internal/cogevo/cmd/...` 全部 ok（`exp002r` 443.9s）。
- 独立定向复验、Preflight、Stage 1 结果与对账：见 §7；在线结果待填。

## 7. `0f46a219` 独立复审发现与修复（接管后）

复审来源：OMP `TakeoverDiffReview` 复现测试（7 项失败）与 `TakeoverReviewOpusFresh`（结论 DEFECTS，2 项缺陷 + 5 项备注）。DeepSeek/Kimi 复审未产出结论。

| # | 发现 | 分类 | 处理 |
|---|---|---|---|
| B | 内容形状故障全局停机并按全额预留锁定，单次授权在第 1 题即耗尽 | 阻断（结果完整性/单次授权） | `errHaikuContent`：结算 Usage，仅该臂 `provider_failure` |
| A | 原生请求丢弃 `temperature`，报告却记录 0 | 阻断（报告真实性） | 显式发送 `temperature:0` |
| R3 | 转义（`\u002d`）后的凭据回显绕过字节检测 | 阻断（凭据） | 解码后逐字符串深度扫描 |
| R4/R5 | 1h 缓存写入按 5m 计价；`output_tokens_details`/`cache_creation` 未知键被接受 | 阻断（计费准确） | 闭合键集，1h 非零停机 |
| R2 | Preflight 接受缺失缓存桶，Stage 1 拒绝 | 修复（成本低） | 四桶统一必填 |
| R1 | 其他端点/模型的 Preflight PASS 可解锁 Stage 1 | 修复（成本低） | 校验 Preflight claim 的端点与模型 |
| N3 | 端点非法在认领后才拒绝，白耗授权 | 修复（成本低） | 认领前校验 |
| R6 | 摘要校验与执行器读取之间替换任务仓目录（TOCTOU） | 非阻断，P3（V1 R2 T1 E2 = 32） | 本机单用户、需人为换目录；延后 |
| R7 | 首个分叉请求缓存断点位置在三臂间不同 | 非阻断，P3（V2 R1 T2 E3 = 38） | 仅影响计费桶，不影响模型所见 Token；如实披露 |

独立复验（Antigravity 子代理，Gemini Pro，未参与实现）：**PASS**，0 阻断；7 项全部确认关闭，另含真实回执形状兼容、内容故障路径的超报/持久化失败/步数与任务上限、Preflight 请求字节不变（655 B，SHA-256 `8aa07873…`）。3 项非阻断延后为 P3：REV3-01 Preflight 回显检测仅字节匹配（Preflight 不落盘文本，Stage 1 已深度扫描）；REV3-02 内容故障块后接 thinking 块时按内容故障处理（thinking 计费已另行停机）；REV3-03 重复键遮蔽的未投影字段（投影结构拒绝重复键，无法到达执行器或磁盘）。全量 `go test -race ./internal/cogevo/exp002r/ ./internal/cogevo/cmd/...` ok（`exp002r` 430.5s），`go vet`、`gofmt` 无输出。

红/绿证据：`stage1_haiku_findings_test.go` 在 `0f46a219`（仅加 `errHaikuContent` 测试垫片）上全部失败——含“第 1 题后 `provider_billing_unconfirmed` 停机，attempted=1/20”；修复后 `go test -run 'Haiku|Stage1Haiku'` ok。

## 8. 在线 Preflight #2（Owner 授权 A+B，2026-12-04）

| 项 | 值 |
|---|---|
| 二进制 | `e0818dbf`，SHA-256 `37897ef8…4028` |
| 授权 | `haiku-preflight-0194f41aac2beddefbe132b83a41aa02`（已消费，永不复用） |
| 第 1 笔 | request id `exp002r-haiku-afc793f8004bc741e97f52b3d1d97e0b-1`，`2026-12-04T14:51:23Z`，HTTP 200，模型 `combo/claude-haiku-5-5`，Usage 493/55/0/0（新校验器通过），`X-Client-Request-Id` `303f94f1-3612-448f-9ae1-cc798a6bde06` |
| 判定 | `CONTENT_PROTOCOL_INVALID` → `STOPPED`；第 2 笔未发送；Stage 1（B）因无 `PROTOCOL_PASS` 未启动、未认领 |
| 扣费 | `PENDING_RECONCILIATION`（预留 $0.10 锁定）；按 request id/时间与 Sub2API 账单对账 |

**原因（推断，响应体按设计未保留）：** 本地 Sub2API 源码（`gateway_upstream_response.go`）对原生 Anthropic 响应只改写 `model`，内容块为上游原样。旧校验要求 text 块恰 2 键、tool_use 块恰 4 键；Anthropic 文档化的仅输出字段（`tool_use.caller`、`text.citations`）会使合法块被拒。两次真实失败（Usage、Content）同属“严格解析 vs 真实网关形状”，按两次失败规则改为受约束方案：

- `haikuBlockShape`：必需字段之外仅接受惰性形态（`text` 块的 `citations:null`、`tool_use` 块的 `caller:{"type":"direct"}`），其他一律失败关闭——Preflight 以 `CONTENT_PROTOCOL_INVALID` 停机；Stage 1 结算 Usage 后记 `errHaikuContent`，仅该臂 `provider_failure`（未知/私有块类型仍全局停机）。响应扩展字段从不回放（下一轮请求只用必需字段重建；Stage 1 末块 `cache_control` 见 §3）。
- 必需字符串字段（`type`、`text`、`id`、`name`）为 JSON `null` 时一律拒绝（`haikuJSONString`），与 Stage 1 `*string` 投影一致，避免 Preflight 放行而 Stage 1 拒绝（复验 REV4-01）。

独立复验（Antigravity 子代理，Gemini Pro，未参与实现）：首轮 0 阻断、2 项非阻断（REV4-01 null 字符串，评分 58；§8 措辞，评分 36），均已修复；复核 **PASS**（scratch 覆盖测试 20/20）。本 delta 验证：修复前全量 `go test -race ./internal/cogevo/exp002r/ ./internal/cogevo/cmd/...` ok；REV4-01 修复后定向 `go test -run 'Haiku|Stage1Haiku'` ok，`go vet`、`gofmt` 无输出。
- 新增 `content_faults` 固定故障码诊断（不记录字段名/值），若再次失败可直接定位规则。

## 9. 在线 Preflight #3 与 Stage 1 两次启动（Owner 授权，2026-12-04）

| 项 | 值 |
|---|---|
| 提交 | `53aeeb02`（树 `40e5cca5`），已推送 |
| Preflight A' | 二进制 `CGO_ENABLED=0`，SHA-256 `3fa26289…e006`；授权 `haiku-preflight-0b03ecb8a379c3de2a5e571cdccfb1c1`；**`PROTOCOL_PASS`** |
| A' 第 1 笔 | `exp002r-haiku-f4b14a0a5fd21305bc46e109727114bb-1`，`2026-12-04T16:15:33Z`，HTTP 200，Usage 493/55/0/0，`X-Client-Request-Id` `64d0de00-4be6-4190-ba6f-4f8e5e38832d` |
| A' 第 2 笔 | `exp002r-haiku-f4b14a0a5fd21305bc46e109727114bb-2`，`2026-12-04T16:15:35Z`，HTTP 200，Usage 600/6/0/0，`X-Client-Request-Id` `60b18112-9b08-437c-abe1-fcb9ef9512d4` |
| Stage 1 #1 | 同一 `CGO_ENABLED=0` 二进制；授权 `haiku-stage1-58c7478173aa4e69ee64e74e63aab422`（已消费）；`STOPPED`：`OS kernel sandbox unavailable`；**0 请求、0 Token** |
| Stage 1 #2 | `CGO_ENABLED=1` 重建同一提交，SHA-256 `f2f041b6…5af9`；授权 `haiku-stage1-8b4ad393c641e687fb81de1b825ded19`（已消费）；`halted_incomplete`，`provider_billing_unconfirmed`，attempted 1/20 |
| #2 唯一请求 | `S1-01-prefork-s1`，`2026-12-04T16:19:40Z`，**HTTP 400**，Usage 无；本地不确定锁定 6004 Token / $0.014196（本地预留，非账单） |

**Stage 1 #1 根因（接管方构建错误）：** `launch_darwin.go` 为 `//go:build darwin && cgo`；以 `CGO_ENABLED=0` 构建时编入 `launch_unsupported.go` 桩，恒返回 `ErrSandboxUnavailable`。执行器按设计失败关闭，未发送请求。今后 Stage 1 二进制必须用 cgo 构建（`go version -m` 显示 `CGO_ENABLED=1`，`nm` 可见 `spawn_bootstrap`）。

**Stage 1 #2 根因（源码确认）：** 本地 Sub2API `service/gateway_request.go` `validateClaude55Request` 对 `claude-haiku-5-5` 拒绝 `temperature` ≠ 1（"does not support non-default temperature"），亦拒绝 `top_k`、非 0.99 的 `top_p` 及 temperature 与 top_p 并存。Stage 1 自 `e0818dbf` 起发送 `temperature:0`；Preflight 不发送 temperature，故通过。该校验在 `gateway_forward.go:145` 转发上游之前执行，推断未产生上游计费（以部署版本与本地源码一致为前提，待账单对账确认）。

按两次失败规则（Usage → Content → 请求参数，第三次在线失败），停止自主修补，交 Owner 决定：省略 temperature（模型默认值，报告须如实披露“温度未设定/模型默认”，不再声称 0），或更换支持 `temperature:0` 的模型。

## 10. Overnight 自主执行接管：Haiku 温度参数统一与最终二进制预检（2026-12-05）

依据 Owner 2026-12-05 自主执行任务书（首选 `combo/claude-haiku-5-5` 最多一次新 Stage 1 正式运行；若有效实验开始前再现上游兼容性故障则切换 `combo/deepseek-v4.1-flash`；共享本轮新增预算上限 1,300 请求 / 12,000,000 Token / $15 本地预留阈值）：

1. **删除 Haiku `temperature` 并统一请求构造**：从 `haikuMessagesRequest` 移除 `Temperature` 字段，引入 Preflight 与 Stage 1 共用的 `marshalHaikuMessagesRequest`；`buildStage1HaikuRequest` 对非空 `temperature` 失败关闭（`HAIKU_TEMPERATURE_NOT_SUPPORTED`）。
2. **复用 Preflight #3 `PROTOCOL_PASS` 证据**：`haikuRequest` 产出字节与 SHA-256（655 B，`8aa07873…`）100% 不变；Stage 1 省略 `temperature` 后顶层参数信封与 Preflight #3（`haiku-preflight-0b03ecb8a379c3de2a5e571cdccfb1c1`）完全一致，无需重复付费发送 Haiku Preflight。
3. **同步 `ModelConfig`、快照身份与报告**：新增 `Stage1HaikuModelConfig()`（`TemperatureOmitted=true`），自定义 JSON 序列化在省略温度时输出 `temperatureOmitted:true` + `temperatureMode:"provider_default_omitted"` 且不输出 `"temperature"`，保证 `ForkSnapshot` 哈希与 `report.json` 诚实反映模型默认温度；Gate A DeepSeek/Mock（`TemperatureOmitted=false`）序列化字节 100% 不变。
4. **防错编译消耗授权与最终二进制预检**：`stage1-describe` 强制调用 `CurrentSandboxInfo()`、`VerifyCorpusManifest`（123/123）及 `stage1HaikuSampleRequest()`；`RunHaikuStage1` 在认领单次授权目录前先校验 `CurrentSandboxInfo()`，杜绝 `CGO_ENABLED=0` 误建二进制消费授权。


## 11. 本轮实测收尾与统一报告索引（2026-12-04）

- **Haiku Stage 1 单次授权实测**（`22daf566` / 二进制 `2f20ab7e` / Sol 独立复验 `PASS_WITH_NON_BLOCKING` / 授权 `haiku-stage1-50a5f669a7fc1169746829fa0e7a6346`）：20/20 题尝试、51/51 笔上游 `HTTP 200` 结算（`154,317` tokens，本地最坏预留 `$0.189273`，目录阶梯估算 `$0.061810`，整体缓存命中 `60.94%`、热缓存 `88.20%`），但 15/20 题因 `HAIKU_CONTENT_PROTOCOL_INVALID`（本地 `HTTP 502`）在 prefork 终止，5/20 题 `forkless_task`，产出 `0` 有效分叉、`0` 实验臂。按 §3/§8 停止继续修补 Haiku。
- **DeepSeek 独立备用路径**（`5cb9c2f4` / 二进制 `c377d8d8` / Sol 独立复验 `PASS` / 授权 `deepseek-preflight-60a0a050710498224af1b1413946c899`）：Preflight 首笔（`exp002r-deepseek-361e28c08c473b9030c3381ca7b54981-1`）返回 `HTTP 200` 但 `NON_JSON_RESPONSE`，立即停机（0 重试、0 第 2 笔、0 Stage 1 请求、`$0.10` 本地预留锁定）。按 §9 停止全部付费操作，不切换第三个模型。
- **完整 16 项统一执行报告**：见 [`docs/cognitive-evolution/experiments/EXP-002-R/EXP002R_STAGE1_EXECUTION_REPORT.md`](experiments/EXP-002-R/EXP002R_STAGE1_EXECUTION_REPORT.md)。

---

## 12. 2026-12-05 Haiku Provider 兼容性整合与合并授权申请（零新增线上调用）

- **代码提交**：
  - `c48217331dea6966cf2601399d8f3c3a96ae2dcc`：对照只读 Core `provider/anthropic/`（未改 Core 共享代码）整合 Haiku 内容投影、21 项无敏感内容固定枚举诊断（写入 `LedgerEntry.ContentFaultCode` 与 `report.ContentFaultCounts`）、4 断点静态前缀与分叉边界 Prompt Cache 及 `Stage1CacheBreakdown`、独立 1 题合成全链路 Canary（`haiku-canary-corpus/`，`stage1-canary-describe` / `stage1-canary-run`，9 链路硬核验）。
  - `2c44b14fbaacdeb520f54cbc4c798d496af749e1`：修复 Codex GPT-6.2 Sol 发现的 1 项 P1 阻塞项（在 `projectStage1HaikuResponse` 前置全响应 Pass 1 fail-closed 预扫，防止前序畸形内容块遮蔽后续隐藏推理/私有字段/未知语义块）。
- **已验收二进制**：`/tmp/exp002r-haiku-preflight-2c44b14f`（SHA-256 `075d44d24ce002a38cb27a801e08215818c3a6ead54ec2fa34b19c219b10272f`，`CGO_ENABLED=1`，`darwin/arm64`，含 `spawn_bootstrap`；`describe` 保持 655 B `8aa07873…`；Canary 6/6；Stage 1 123/123）。
- **独立复核裁决**：OMP `local/combo/gpt-6.2-sol`（Agent `b57fdc7b-0633-4189-b080-10ce7f5220fa`）增量复核 **`PASS`**（6/6 定向离线 `-race` 测试 6.509s 通过；0 项未闭环 P0/P1；1 项 P3 非阻塞观测登记跟踪）。
- **合并授权申请（Part A 合成 Canary + 条件放行 Part B 新一轮 20 题 Stage 1）**：见 [`EXP002R_HAIKU_CONSOLIDATION_AND_AUTH_REQUEST.md`](experiments/EXP-002-R/EXP002R_HAIKU_CONSOLIDATION_AND_AUTH_REQUEST.md)（勘误：该文档正文中 Preflight #3 授权 ID 尾段误笔录为 `...78f605`，实际落盘及 Canary 绑定均为准确值 `haiku-preflight-0b03ecb8a379c3de2a5e571cdccfb1c1`）。

---

## 13. 2026-12-05 Part A 合成 Canary 实测与离线诊断（Part B 按约未启动）

- **授权与执行**：依据 Owner 批准的合并授权方案 1，执行 Part A 独立 1 题合成 Canary（授权 ID `haiku-canary-20261205-56d217e4b23b91ad`，二进制 `075d44d24ce002a38cb27a801e08215818c3a6ead54ec2fa34b19c219b10272f`，不可变证据目录 `~/.lumen-exp002r-haiku-canary/866d3ff7a4f4fc8cb5b5a9a170022c366c1d22293636f5394667372e6d37264c/`）。
- **核心结果**：裁决 **`CANARY_INCOMPLETE_OR_FAILED`**（9 链路 6 PASS / 3 FAIL）；**按停机条件未启动 Part B 20 题 Stage 1（0 笔 / $0.00）**，当前严格停止全部付费调用。
  - **突破**：首次在线跑通 `prefork → 真实 t* 分叉 → 沙箱恢复 → Verifier 通过` 闭环，`silent_control`（5 req / 4 tool calls）与 `inject_hint`（4 req / 5 tool calls，解析先例 `prec_canary_01_hist#1@1`）两臂均 `VERIFIER_PASS:CANARY-01`；11/11 笔上游 `HTTP 200` 精确结算（`42,366` tokens，本地最坏预留 `$0.030379`，`ActualCostStatus = UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`），零停机、零未确认请求、零隐藏推理。
  - **Prompt Cache 实测**：全部 11 笔绝对未缓存输入仅 **`2` token/笔**（合计 `22 / 40,286 = 0.055%`）；冷启动 `0.00%`（`cw=2,305`）；分叉首轮合计 `92.74%`（`silent_control-s1` `82.00%`、`inject_hint-s1` `97.16%`、`placebo_hint-s1` **`98.87%`** 超过 98% 目标）；臂后续轮次 `87.63%`（峰值 `97.26%`）；总体 `83.70%`。
  - **唯一故障与离线诊断**：`seq=11`（`CANARY-01-placebo_hint-s1`）上游 `HTTP 200`、Pass 1 预扫与块形态/工具名校验全部通过，仅 `stage1_haiku.go:614` 调用 `validateOpenAIToolCall` 命中单一固定诊断码 **`TOOL_ARGS_INVALID`** 并返回臂级 `HTTP 502` 终止整臂。源码诊断发现该校验把 4 类模型参数错误折叠为单码，且与 Core `provider/anthropic/wire.go` 及 EXP-002-R 自有 `tools.go`（`ToolDispositionUnsupportedCapability`）职责错位——把模型侧工具参数失误当作致命 `HTTP 502` `infra_incomplete` 杀死整臂。
- **统一实验与诊断报告（含方案 A/B 决策项）**：见 [`EXP002R_HAIKU_CANARY_EXECUTION_AND_DIAGNOSIS_REPORT.md`](experiments/EXP-002-R/EXP002R_HAIKU_CANARY_EXECUTION_AND_DIAGNOSIS_REPORT.md)。

---

## 14. 2026-12-05 方案 A 工具错误分层改造、Canary 通关与 20 题 Stage 1 实测收官

- **代码提交与独立复核**：
  - `115166002349cc15408c7960ac359b459f0d1d73`（已推送）：按 Owner 方案 A 完成 L1/L2/L3 工具错误语义分层（L1 协议/安全失败关闭 vs L2 `TOOL_ARG_*` 由 `tools.go` 零副作用返回 `ToolDispositionUnsupportedCapability` 供模型自纠；非 Haiku `validateOpenAIToolCall` 零放松），并在 4 断点 Prompt Cache 不变基础上补齐 6 项缓存/输出指标（`uncached`、`cacheWrite`、`cacheRead`、`nonCacheReadInput`、`output`、真实命中率）。
  - `d32aef6d8b9ea3edbd9eb439d02f4251c3c7308f`（已推送）：修复 OMP `local/combo/gpt-6.2-sol` 首轮发现的唯一 P1 测试字面量回归（`stage1_haiku_test.go:112` 补齐 `NonCacheReadInput`）。
  - **独立验收**：OMP `local/combo/gpt-6.2-sol`（Agent `09d2d7f3-3ba1-443a-8bc0-dc3daa620fbc`）二轮复验 **`PASS`**；二进制 `/tmp/exp002r-haiku-preflight-d32aef6d`（SHA-256 `9b63f0b949679dc827b1c01b58e4929730b434db9372568efe9928bd7ec3e4e5`，`CGO_ENABLED=1`，含 `spawn_bootstrap`，`describe` 655 B `8aa07873…` 合法复用 Preflight #3）。
- **Part A 新合成 Canary（`CANARY_FULL_CHAIN_PASS`，9/9）**：
  - 授权 `haiku-canary-20261205-385325be5b986ee3`，不可变证据目录 `~/.lumen-exp002r-haiku-canary/a6f64d266454db4ba8e1bf7954f8901263b0a68cf033ddb7192e88a5c1270483/`。
  - **9/9 全链路通过，3/3 臂均 `VERIFIER_PASS:CANARY-01`**；15 笔 `HTTP 200`、`60,183` tokens、本地最坏预留 `$0.042471`（目录阶梯估算 `$0.013971`）、总体缓存命中 **`86.05%`**（分叉首轮 `91.41%`、臂后续 `89.30%`）、0 次 L1 故障、2 次 L2 `TOOL_ARG_MISSING_REQUIRED`（`inject_hint` / `silent_control` 各 1 次）均自纠成功。
- **Part B 冻结 20 题 Stage 1（`STAGE1_COMPLETED`，20/20 尝试，0 代理停机，0 有效分叉）**：
  - 授权 `haiku-stage1-20261205-e4d5f32f2df6c4fb`，不可变证据目录 `~/.lumen-exp002r-haiku-stage1/a6eb4930204981a3b4a4fa329be80e07f63f5e1b9b09118c1d9b5a09497a468c/`。
  - 151/151 笔上游 `HTTP 200`（`559,046` tokens、本地最坏预留 `$0.404338`、目录阶梯估算 `$0.133252`、总体缓存命中 **`88.98%`**、热 prefork `89.37%`、零停机/零未确认/零隐藏推理）；L2 `TOOL_ARG_MISSING_REQUIRED` 共 `43` 次（`41` 次为空 `{}`，`2` 次为 `S1-09` `edit_file` 缺参）全部软着陆未停机；仅 `S1-19` `seq=141` 出现 1 次 L1 `TOOL_DISABLED` 并被单题隔离。
  - **有效分叉数 = `0`**（13 `forkless_task` + 6 `unmatched_no_precedent` + 1 `prefork_infra_error`）：离线轨迹证实 20 题中 Haiku 在编辑 `src/*.py` 前从未先运行 `unittest`（10 题直接修完一次跑通；6 题改后触发与原先例不匹配的次生报错；2 题因空 `{}` 参数耗尽 10 步；1 题第 10 步测通耗尽步数；另发现 4 题在 prefork 主动调用 `recall`/`read_precedent` 存在跨臂盲化污染风险）。
  - 维持 **`StatisticalClaimAllowed = false`** 与 **`ActualCostStatus = UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`**，停止全部付费调用，待 Owner 决定后续协议修订方向。
- **最终统一交付报告**：见 [`EXP002R_OPTIONA_CANARY_AND_STAGE1_FINAL_REPORT.md`](experiments/EXP-002-R/EXP002R_OPTIONA_CANARY_AND_STAGE1_FINAL_REPORT.md)。
