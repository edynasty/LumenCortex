# LumenCortex Core 最终独立验收

审核分支 `review/core-final-independent-acceptance-20261125`，工作树 `wt/core-final-independent-acceptance-20261125`，
证据目录 `bench/evidence/core-final-independent-acceptance-20261125/`（工作区根目录下，不在 Git 内）。
审核时间 2026-11-25 至 2026-11-26（Asia/Shanghai）。本文件是本轮唯一交接入口。

## 0. 结论

**最终结论：`REMEDIATED_PENDING_INDEPENDENT_VALIDATION`**

| 对象 | 代码已实现 | 测试已通过 | 目标环境已验证 | 人工已验收 |
| --- | --- | --- | --- | --- |
| 冻结候选 `342b4b7`（交接 `c6324ab`）原样 | 是 | 自带门禁全绿，但本轮探针在其上复现 5 个产品缺陷 | 否 | **不接受原样合并** |
| 修复后审核分支 `5925f5b` | 是（本地提交，未 Push） | 是：Build、Vet、全量 Test、13 包 Race、两项 103 请求回放、Cache×Reasoning 组合各一次通过 | 否（仅 darwin/arm64，本地回环假端点） | 否：本轮 9 个提交待未参与修复的审核者复核 |
| 真实模型能力 | 不适用 | **未执行** | 否 | 否 |

- **Core 工程验收**：`REMEDIATED_PENDING_INDEPENDENT_VALIDATION`。冻结候选通过了它自己的全部门禁，却带着 2 个 P1、2 个 P2、1 个 P3 产品缺陷（其中 3 个是相对 `main` 的行为退化），集中在两处：Reasoning Effort 的本地拒绝与输出规划（V2 的 `c415dfc` 与 `342b4b7`），以及评审费用告警（`main` 已有的一种漏报加上 Stage 2 新增的一种）。缺陷已逐项修复、单独提交、红绿复现，并由未编写该修复的只读会话逐项复核。按「发现者修复、修复者不得自授独立 PASS」规则，本人不能给自己的 9 个提交签发 `INDEPENDENT_PASS`。
- **真实模型能力验证**：`NOT_RUN`。本轮没有让被测 Core 向任何模型端点发送请求，没有运行 TB2。**不声明 Agent 成功率提高，不声明缓存率达到 98%。** 生产网关是否转发 Reasoning Effort、上游实际执行强度均为 `UNKNOWN`。
- 模块裁决（详见第 4 节）：整合完整性通过；A Agent Intelligence 通过；B Cognitive Core 与 Context Space 通过；C 缓存架构在修复 FIA-06 后通过，CF-03 至 CF-06 的保留/拒绝/暂缓决定依据充分；D Reasoning Effort 原样不通过，修复后通过；E 五项 Finding 中 F-01 至 F-04 确认，F-05 的声明成立但实现不完整，由本轮 4 个提交补齐。

需要 Owner 决定的事项只有三件：

1. 指定一名未参与本轮修复的审核者，复核 `c6324ab..5925f5b` 中本轮的 9 个提交（复核路径见第 9 节）。通过后，可合并的候选是本审核分支，不是 `342b4b7` / `c6324ab`。
2. 真实模型验证需要单独授权新的 Cohort；本结论不能替代它。
3. 第 6 节 O-07（删除 Note 后历史 `note_write` 行仍在 Transcript）是产品策略问题，不是候选缺陷，需要 Owner 表态是否要求删除即清洗历史。

前两件与 O-07 已登记到工作区 `TODO.md`（`CORE-FINAL-ACCEPTANCE-20261125`、`CORE-FINAL-ACCEPTANCE-P3-OBS`；该文件不在 Git 内）。

## 1. 审核对象、基线与整合完整性

### 1.1 身份（全部由 Git 对象核验，收据 `logs/git-facts-seal-5925f5b.log`）

| 角色 | SHA | 核验结果 |
| --- | --- | --- |
| Core `main` | `b21049cee148d9273313de2eadd4e2ad29bc10a1` | 审核前后一致，未修改 |
| R5 Cognitive Core | `185b7d91e2c760ebac537df20aac8a3b2c6ac920` | 是候选的祖先 |
| Notes 独立验收候选 | `e87d97fffc1580ecb5db41ca20e94598829bef1a` | 是候选的祖先 |
| Agent Intelligence V2 代码 | `da92e0110bad03cc9b51a2a3fe3ef94219afdb04` | 是候选的祖先；其文档提交 `1847465` 是合并的第一父 |
| Cache Stage 2 | `4b7a3547524c162bea94a6da08831e74a3420f91` | 是候选的祖先；合并的第二父 |
| 整合合并 | `1e205eee29bcd9876b4da2e23fe4aaf6f03fd5d5` | 父为 `1847465` 与 `4b7a354`，合并基为 `b21049c` |
| 冻结候选代码 | `342b4b7962e324cfbb0aa7e6eb4071800ce6039e` | 审核对象 |
| 交接文档 | `c6324ab94d83afb5caf8645e21eb5daf063a2445` | 只新增交接文档 1 个文件（+235 行） |
| 修复后审核头 | `5925f5b86cd74cfcb95aae8e3726669c1d273f69` | Tree `d2241eaf038c221ef70350330f90e999055414fc`；最后一次产品代码变更是 `f265c4d` |

实际拓扑（与任务书的基线清单一致，但 Stage 2 是从 `main` 而不是从 R5 分出的）：

```
b21049c(main) ─ 185b7d9(R5) ─ f5f2443 … e87d97f(Notes) ─ 468df7e … da92e01(V2) ─ 1847465 ─┐
      └──────── 0cf717f ─ fec75e5 ─ 4b7a354(Stage 2) ─────────────────────────────────────┴ 1e205ee(merge)
1e205ee ─ e6e7e1f ─ 1cd7f11(F-01) ─ 7ebfd96(F-02) ─ 0cd351d(F-03) ─ bbe3269(F-04) ─ 342b4b7(F-05) ─ c6324ab(handoff)
c6324ab ─ 20c5f6e(Carbon) ─ 75f01ad ─ 08efc33 ─ bb9e0c3 ─ 8da710c ─ 53bfab3 ─ f265c4d ─ b371fd2 ─ 8751e23 ─ 5925f5b
```

### 1.2 整合完整性

- `b21049c..342b4b7`：33 个提交、2 个合并；132 个文件，+12324 / −430；非测试 Go 49 个文件 +2241 / −366，测试 Go 53 个文件 +8099 / −49。
- **合并提交没有手工改动**：用 `git merge-tree --write-tree` 机械重算 `1847465` 与 `4b7a354` 的合并，得到的 Tree `0970dc8b31e13a9aab0ff1f8ef3cf30e9dd37eab` 与合并提交记录的 Tree 相同。V2 侧改 87 个文件，Stage 2 侧改 40 个，两侧都改的 9 个（`docs/go-provider.md`、`internal/agent/loop.go`、`internal/agent/send.go`、`provider/anthropic/client.go`、`factory.go`、`response_test.go`、`wire.go`、`runtime/hub_control.go`、`runtime/verification.go`）；单侧文件的合并结果不等于该侧版本的为 0 个。因此 Cognitive Core、Notes、Context Space、V2、Stage 2 的修改全部保留。文本合并干净不等于语义正确：这 9 个文件的语义由第 5 节的门禁和探针覆盖。
- **未引入 PyTorch 专项 Prompt**：`b8ce9f2` 不是候选也不是审核头的祖先；它的特征字符串在审核头命中 0 次，它新增的两个文档不存在。
- **Configure Harness 不是生产依赖**：`887e96b` 不是祖先；它的三个文件不存在；生产 Go 引用 `benchmarks/tb2` 0 处；`go.mod`、`go.sum` 与 `main` 逐字节相同。
- 生产 Go 中的 Benchmark/任务名只有 1 处注释（`internal/agent/loop.go:471`），没有以它为条件的规则、常量或分支（`logs/scope-checks-5925f5b.log`）。

### 1.3 原始证据与历史清单

实施者证据目录 `bench/evidence/core-agent-capability-finalization-20261125/`：`SHA256SUMS` 自身哈希 `a3d0dbd8a412534a24417afbf78506076610192a7b880fd9ff84b7098e83b754`（与交接文档记载一致），**60/60 匹配**，0 缺失，目录中除清单自身外没有未登记文件。它引用的 7 份历史清单，清单自身哈希全部与记录一致，条目 9 + 10 + 58 + 62 + 25 + 308 + 16 = 488 项全部匹配（`logs/verify-inputs-seal-5925f5b.log`）。历史失败日志均在，未删除、未覆盖。

## 2. 审核方法与边界

- 独立工作树从 `c6324ab` 创建；实施者工作树只读，全程 `HEAD c6324ab`、状态干净。
- Carbon 的并行验收先于本轮提交了 `20c5f6e`（CARBON-F01）。为避免两个写者改同一文件，本分支 Fast-forward 到 `20c5f6e` 后再继续；本轮对它做的是独立复核，不是编写。没有 Reset、Rebase、Amend。
- 每个门禁经 `gate.py` 运行：干净环境、空 `HOME`、`GOPROXY=off`、`GOWORK=off`、`GOFLAGS=-p=2`、`GOMAXPROCS=4`，无凭据；每次调用写一份不可覆盖的收据（命令、起止 UTC、退出码、运行前后的 HEAD/Tree/脏状态）。共 140 份收据，无一在运行中 HEAD 变化。
- **每个头的全量测试只运行一次**，没有通过重跑挑选绿色结果。36 份非零收据全部保留并分类（第 5.5 节）。
- 被测 Core 的所有请求都发往进程内假 Provider 或回环 `httptest`。未修改 `main`、历史 TB2 任务/Verifier/Reward/结果、共享 Sub2API、Owner 的 `AGENTS.md`；未 Push、Merge、Tag、Release。
- 已裁决的 KEEP_EXISTING / REJECT / DEFER 未重新打开；只审查整合差异及受其影响的接口。两个子代理只读地图（模块 A、B）只作线索，裁决依据是本人阅读、命名测试、探针与变异体。

## 3. Finding Ledger

完整台账见证据目录 `FINDINGS.json`（每项含触发条件、影响、根因、修复、红绿收据、复核者与模型）。

### 3.1 产品缺陷

| ID | 级别 | 来源 | 触发与实际影响 | 修复提交 | 红 → 绿 |
| --- | --- | --- | --- | --- | --- |
| CARBON-F01 | P1 | V2 的 `c415dfc` 引入适配器本地拒绝；合并点 `1e205ee` 上 Legacy 与 Adaptive 的这类拒绝都被计为已发送，`342b4b7` 的规划只补上了 Legacy。`main` 没有这项拒绝，直接发送请求 | Anthropic Adaptive 模型配置了 `limit.output`，运行请求的 `max_tokens` 超过它：规划放行，适配器零网络拒绝，但被记为已发送请求（`Usage.Requests=1`、`Spend.ModelRequests=1`、估算 Token 与费用、Request Envelope） | `20c5f6e`（Carbon） | 本轮探针在 `c6324ab` 独立撞到；在未修产品树上跑 Carbon 的测试 exit 1，`20c5f6e` exit 0；受影响 5 包 Race exit 0 |
| FIA-01 | P1，**退化** | `342b4b7`；`main` 与合并点 `1e205ee` 行为正确 | Legacy Budget 模型，显式或默认 Effort 不在该模型 `reasoning.efforts` 列表内（例如 `max` 对 `[low medium high]`）：首个请求之前就以 `failed / provider:bad_request` 结束。全局 `effort.default` 不在某模型列表内时，该模型上每次运行都失败；Failover 链上会在第二候选处失败。文档契约（`docs/go-provider.md`，`ClampEffort`）及同一候选的 Adaptive、OpenAI 兼容路径都是「贴合到列表内档位」 | `08efc33` | 2 个测试 10 个子用例失败 → 2 个测试 27 个子用例通过 |
| FIA-02 | P2 | `342b4b7` | Legacy Budget 模型，请求自身的输出预留装得下该 Effort，但运行的 Token 预算或费用上限剩余装不下（显式、默认、Auto 皆然，含缓存标记被拒后的无标记回退）：以 `failed / provider:bad_request` 结束且不带 `ErrBudgetExhausted`，把**预算停止误报为请求错误**。两种情况都没有发出请求 | `75f01ad` | 9 个子用例失败（`want kind budget:tokens`）→ 19 个子用例通过 |
| FIA-04 | P2，**退化** | `342b4b7`；其父 `bbe3269` 与 `main` 行为正确 | Legacy Budget 模型，Auto Effort，`reasoning.efforts` 中没有不高于 `effort.auto.max` 的档位（例如 `[xhigh max]` 对默认上限 `high`）：每次运行都在首个请求前 `bad_request`。契约（规则 `effort.auto_unavailable`）是发送不带 Reasoning 参数的请求 | `bb9e0c3` | 5 个子用例失败 → 6 个通过；四棵树归因：`b21049c` 0、`bbe3269` 0、`342b4b7` 1、`bb9e0c3` 0 |
| FIA-06 | P3（一种情形是退化） | `main` 已漏报评审通过的情形；Stage 2 的 `0cf717f` 新增一种 | 设置了 `costWarningUsd`，独立评审使费用越过告警线或留下未知费用，且此后运行不再结算任何请求：运行结束而没有 `budget.warning` 事件。有费用上限时，「评审发出后失败」这一情形在 `main` 上会告警，候选上不会。准入、结算与上限本身正确 | `f265c4d`（产品代码 3 行） | 3 个子用例失败（`budget.warning=0`）→ 4 个通过 |

### 3.2 ADR 与代码矛盾（仅文档提交，逐个用 `docs_only_delta.sh` 证明不改任何 Go 构建或测试输入）

| ID | 级别 | 矛盾 | 提交 |
| --- | --- | --- | --- |
| FIA-03 | P3 | V2 的 `468df7e` 替换了默认 Prompt，ADR-0019 第 7 节仍描述旧 Prompt（尽早交付可用版本、Notebook 计划、有界实验、后台作业），这些句子已不在 Prompt 中，Conversation Prompt 未被描述 | `8da710c` |
| FIA-05 | P3 | Stage 2 的 `0cf717f`、`4b7a354` 改了费用模型，ADR-0019 第 6 节仍写价格只有 `{input, output}`、不建模缓存折扣 | `53bfab3`，返工 `b371fd2` |
| FIA-07 | P3 | ADR 把超支上界写成「至多该请求的 `max_tokens`」。准入用运行时对输入的估算，结算用 Provider 上报的输入：实测 Token 预算 20 000 的运行被准入后结算 3 000 001 Token；按每百万输入 1 美元计，费用上限 1 美元的运行结算 3.00 美元。句子来自 `main`（`67e7dc9`），代码未改 | `8751e23` |
| FIA-08 | P3 | ADR 未定义「已发送」。完成调用在任何网络调用之前就返回错误的请求，会按一次失败的已发送请求结算（输入按估算），可重试错误每次尝试结算一次：API Key 末尾带换行时 0 次 HTTP、2 至 3 次结算。句子来自 `main`，代码未改 | `8751e23`，返工 `5925f5b` |

### 3.3 实施者五项 Finding 复核

| ID | 提交 | 复核方式 | 裁决 |
| --- | --- | --- | --- |
| F-01 暂停持久化成功后才发布状态与 Revision | `1cd7f11` | 修复前树 exit 1（被拒绝的暂停仍被广播为 `paused`），修复后 exit 0。代码阅读：`Persist` 在 `DebugControl` 自己的锁内调用，回调只触碰 Store、带 2 秒超时、不回调控制器，无锁序反转；拒绝时恢复原状态并返回 `ErrDebugPersistence`（`storage` 退出），什么都不发布；事件在解锁后发出；`./runtime` Race 通过 | 确认 |
| F-02 Cognitive Check 新鲜度隔离 | `7ebfd96`（仅测试，受控时钟） | 生产窗口 `RunReuseWindow = 5 * time.Minute` 在 `b21049c`、`185b7d9`、`342b4b7`、`5925f5b` 相同；`Engine.clock` 只在测试文件中赋值。变异体：窗口永不过期、Fingerprint 不隔离被 Runtime 测试杀死；Check ID、Fingerprint、SpecDigest、Approval Epoch 各自不隔离都被 Store 契约测试 `TestCognitionResultsFailureIsolation` 杀死；其中 Check ID、SpecDigest、Approval Epoch 三项在 Runtime 层存活，因为 Runtime 测试无法单独改变其中一个键（测试自己写明）。交接文档对历史失败只写「与墙钟不连续一致」「原因无法独立确定」，没有把未证明的原因写成事实 | 确认 |
| F-03 DeepSeek Effort Alias | `0cd351d` | 修复前 `xhigh` 序列化为 `max`（exit 1），修复后为 `high`。适配器出口实测：`max→max`、`xhigh→high`、`high→high`、`medium→high`、`low→low`、`minimal→low`、`none→thinking disabled`、未配置则不带任何 Reasoning 字段；配置默认 `max` 也发 `max` | 在适配器出口确认；生产网关转发与上游执行强度 `UNKNOWN` |
| F-04 作业状态未知不得宣布完成 | `bbe3269` | 修复前注入的查询错误被吞掉（exit 1），修复后运行以 `storage` 结束且不发第二个请求；取消时走取消退出 | 确认 |
| F-05 Auto-Effort 不选不可执行的预算 | `342b4b7` | 修复前后红绿成立：Auto 只在装得下的档位中选择，显式与默认档位不被降低 | 声明成立，**实现不完整**：同一提交引入 FIA-01、FIA-04，遗留 CARBON-F01、FIA-02；与 `20c5f6e`、`75f01ad`、`08efc33`、`bb9e0c3` 合起来才闭合 |

### 3.4 状态分栏

| ID | 实现 | 修复者自验 | 非作者复核 | 状态 |
| --- | --- | --- | --- | --- |
| CARBON-F01 | Carbon | Carbon | 本轮（非作者）：确认 | 关闭 |
| FIA-01、FIA-02 | 本轮 | 红绿、探针、全量与 Race | 只读会话 FiaFixVerifier（`combo/claude-opus-5-5`）：确认 | 已修复，待本轮之外的审核者复核 |
| FIA-03、FIA-04 | 本轮 | 同上 | Fia04Verifier（`combo/claude-opus-5-5`）：确认 | 同上 |
| FIA-05 | 本轮 | 同上 | Fia05Verifier（`combo/deepseek-v4.1-flash`）：14 句中 13 句确认、1 句驳回 → 返工；Fia06Verifier（`combo/claude-opus-5-5`）确认返工 | 同上 |
| FIA-06 | 本轮 | 同上 | Fia06Verifier：确认 | 同上 |
| FIA-07、FIA-08 | 本轮 | 同上 | Fia0708Verifier（`combo/claude-opus-5-5`）：5 句中 4 句确认、1 句部分成立 → 返工，返工后确认 | 同上 |

说明：复核会话只读，以保证审核工作树只有一个写者；因此复核会话报告的 FIA-04、FIA-06、FIA-07、FIA-08 由本人担任 Finding Owner 并修复，再交给没有编写该修复的会话复核。这些会话由本轮派发，属于同一轮审核，**不等同于外部独立复核**。

### 3.5 提交说明更正（提交不改写，在此更正）

- `8da710c` 的说明称「强制句与 Gate 纠正次数上限未改动」，实际删去了强制句末尾的「; the prompt carries the rest.」。
- `8751e23` 的说明称「代码在 `main` 上行为相同」，只对运行自身的请求成立：`main` 没有输出与 Effort 规划，对被拒评审的计量也不同；「3.00 美元」对应每百万输入 1 美元的价格。
- `5925f5b` 的说明称 `main` 把适配器拒绝的评审请求结算为「已知费用 0 美元」，只在评审模型配置了价格时成立；未配置时 `main` 记为一次未知费用请求（由复核会话读 `main` 代码得出，未复现）。

## 4. 各模块裁决

### 整合完整性：通过

见第 1.2 节。

### A. Agent Intelligence：通过（无阻断项）

- **结束语义**：无工具调用的回复先过作业 Gate、Workflow Gate，再分流；Conversation 回合直接以回答结束，未完成的 Work Unit 与 Check 保持开启，仅在本回合改动过工作区时裁决一次 Check；Task 运行还要过 Work Unit、必需 Check、可选的验证 Gate 与 Hook。子运行永远不是 Interactive。
- **默认 Prompt**：Task 922 字节 5 行（`main` 为 1539 字节 9 行），Conversation 1013 字节 5 行（`main` 为 791 字节 2 行）；不含任何工具名、文件名、数据集、框架或 Benchmark 词。字节数不衡量能力。
- **Schema、暴露、Registry、权限一致**：单一来源是 Toolset 注册表；Loop 拒绝调用本步未提供的工具，执行前再查一次策略；LSP、作业、`start_task`、`claim_write` 只在有后端或授权时注册；`Capability` 不携带 Schema，不存在 Registry 独有的 Schema。
- **读取、锚点、版本保护与并发编辑**：6 个独立探针通过（一次读取后的连续替换不被强制重读；未读过的文件按唯一片段替换；自己写入后的外部改动仍是冲突；两个会话后写者被拒、重读后恢复且不丢先写者的修改；已删除文件不被旧计划悄悄重建）。
- **后台任务反馈**：有活动作业时不允许结束；纠正消息只提本步提供的作业控制；状态不可读时不发证（F-04）。
- **Cognitive Tools 与 Plugin 可发现性**：Cognitive Tools 只在绑定了认知访问时注册，只靠 Schema 发现，默认 Prompt 不点名。Plugin 接口（`pluginapi` v1，自 `main` 起未改）只有会话导入、事件订阅和导入前 Hook 三种能力，没有工具能力；工具来源只有内置、Core 可选、MCP 和本地适配器四类。
- 没有以工具调用数量作为能力或完成指标的代码，计数只用于预算与批量上限。
- 依据：模块 A 的 36 个命名回归测试在 `5925f5b` 全部通过。观察 O-03 至 O-06、O-10 记入第 6 节。

### B. Cognitive Core 与 Context Space：通过（无阻断项）

- **来源治理**：模型证据不能自授权威；已验证证据必须是 Runtime 产生的 Check 结果；读取时按读者重新评估（来源撤回、版本、宿主绑定、可见范围）。
- **Reader-scoped freshness 与键隔离**：见 F-02。生产五分钟窗口未放宽。
- **Notes 回执真实性**：回执只在与持久化同一事务提交之后才对模型可见，提交失败则运行结束；回执投影在数量、内容与持久 Note 完全一致时才使用，否则回退到由持久 Task State 渲染的规范块。冻结 R5 的 **103/103** 个请求投影回放通过。
- **删除、撤回、权限变化**：来源撤回走 Source Fence，被撤回内容以占位替换，可能复述来源的回答会隔离线程；撤回的知识候选不返回文本。
- **Compact、Resume、Failover、Workflow**：非完整模式、恢复运行、活动 Workflow、窗口压力都回到规范块；每个候选模型各自重建。子代理地图指出 Runtime 层没有测试钉住 Resume 接线，本轮用变异体验证该说法不成立：把 `Resumed` 恒置为假被 `TestInterruptedRunResumesFromPersistedSafeBoundaryWithoutToolReplay` 杀死，让恢复运行继续使用回执投影被两个测试杀死。
- 依据：模块 B 的 26 个命名回归测试通过。观察 O-07、O-13 记入第 6 节。

### C. 缓存架构：修复 FIA-06 后通过

- **CF-01 计量**（8 个独立探针 + 103 请求用量回放）：显式零是观测，缺失或 `null` 不是；畸形计数不使解码失败、不变成数量、不为负；重复 JSON 成员不求和；流式事件按字段累计，后续事件缺字段保留原值；未知价格与部分未知从不当作零；准入按已配置的最高输入费率、不计缓存返利；结算按上报的类别。冻结 R5 记录 **103/103** 个唯一请求 ID 逐条一致（输入 4 468 489、输出 130 075；101 个请求上报缓存读取，3 817 600 / 4 456 419，另 2 个未上报不按零计）。主 Agent 与评审走同一准入与结算；评审使告警到期却不上报是 FIA-06，已修复。子运行继承父运行预算的副本并运行同一个 Loop，这一点只读了代码，未单独执行（O-12）。
- **CF-02 显式缓存**（10 个独立探针）：默认不发标记；按模型 Opt-in，最多 4 个断点，`5m` 不带 `ttl` 字段、`1h` 显式写出；只有精确的结构化 HTTP 400 标记拒绝才回退，近似的错误按普通 Bad Request 结束；回退是一个新的无标记请求，独立准入、计数、结算，只发生一次，携带与被拒请求相同的 Reasoning 规划；取消后不回退；超过 Deadline 不回退；请求预算可拒绝回退；设置了费用上限而缓存费率不全的模型不发标记。回退时运行预算装不下 Effort 的情形原先被报成 Bad Request，属 FIA-02，已修复。
- **CF-03 至 CF-06**：保留、拒绝、暂缓的决定依据充分，接受。生产 Go 中 `previous_response_id`、Warmup、Affinity、Hysteresis、Keepalive 标识符均为 0 处（仅 3 条 SSE 解析注释提到 keepalive）。70 例窗口实验重放与冻结的 `window.csv` 逐字节一致：保留比例 100% 时 Reset 1306 次、无额外遗漏；67% 时 Reset 降到 426 次，但多遗漏 27 168 个证据组·步，支持「不采用迟滞窗口」。未强制增加 Provider Continuation、迟滞窗口、路由亲和或通用状态投影。
- 98% / 99% 是目标，不是测量结果。唯一可得的实测数是上面那份冻结 R5 记录：已覆盖输入的 85.67% 为缓存读取。那是更早一版 Core 的历史计数，不是本候选的测量。

### D. Reasoning Effort：冻结候选不通过；修复后通过

修复后 `internal/agent/effort_plan.go`（167 行）的行为，全部由本轮探针与 8 个变异体钉住：

- 运行请求的 `max_tokens` 超过模型配置的 `limit.output`：Legacy 与 Adaptive 都在准入之前本地拒绝。
- Adaptive Thinking：不规划 Budget，沿用历史规划。
- Legacy Budget，显式或默认 Effort：先按 `ClampEffort` 贴合到模型列出的档位，再检查该档位所需的最小输出；**从不为了装下输出而降低档位**。请求自身预留装不下是 Bad Request；只有运行的 Token 或费用预算装不下，则按该预算结束（`interrupted`，`budget:tokens` 或 `budget:cost`）。
- Auto-Effort：只在不高于上限、且所需输出装得下的列出档位中选择；一个都装不下时，若请求自身预留装得下某档则是预算停止，否则是 Bad Request；列表中没有不高于上限的档位时不带 Reasoning 参数发送。
- **本地拒绝不计为上游请求**：5 个探针断言 0 次 HTTP、`Usage.Requests=0`、`Spend.ModelRequests=0`、无 Envelope（Adaptive 与 Legacy 的输出上限拒绝、Legacy 显式与默认档位装不下、贴合后的档位装不下）；另 2 个探针断言不在列表内的档位贴合后正常发出 1 个请求。
- Cache Policy 回退与推理预算的组合：见 C。
- DeepSeek：显式 `max` 在适配器出口序列化为 `reasoning_effort: "max"` 且 Thinking 开启。实施者的本地正式准入代理转发收据（两侧 Body 哈希一致）本轮只读未重跑；它不是生产网关确认。**生产上游实际执行强度：`UNKNOWN`。**

### E. 五项 Finding：见第 3.3 节

## 5. 测试结果

环境：darwin/arm64，`go1.26.5`，无 `-run` 过滤的包级运行；全部来自 `gate.py` 收据。

### 5.1 各头的完整门禁（每项每头只运行一次）

| 头 | 相对上一行新增 | Build | Vet | 全量 `go test ./...` | 13 包 `-race` | Notes / Usage 回放 |
| --- | --- | --- | --- | --- | --- | --- |
| `c6324ab` | 冻结候选 | 0 | 0 | 0（1836.51 s；44 包通过，6 包无测试） | 0（1196.62 s） | 0 / 0 |
| `08efc33` | CARBON-F01、FIA-02、FIA-01 | 0 | 0 | 0（1032.65 s；44 / 6） | 0（1436.19 s） | 0 / 0 |
| `8da710c` | FIA-04、FIA-03 | 0 | 0 | 0（1111.73 s；44 / 6） | 0（1497.49 s） | 0 / 0 |
| `b371fd2` | FIA-05、FIA-06 | 0 | 0 | 0（969.75 s；44 / 6） | 0（1221.98 s） | 0 / 0 |
| **`5925f5b`** | FIA-07、FIA-08（仅文档） | 0 | 0 | 0（858.09 s，`-json`） | 0（1135.23 s） | 0 / 0 |

Race 的 13 个包：`cmd/lcx-go`、`config`、`internal/agent`、`internal/editing`、`internal/session`、`internal/taskstate`、`internal/toolset`、`internal/verify`、`protocol`、`provider/anthropic`、`provider/internal/wireusage`、`provider/openai`、`runtime`（比实施者的 10 包多 3 个）。5 次运行均 13 包通过，`DATA RACE` 0 处。

### 5.2 最终头 `5925f5b` 的逐测试统计（`logs/full-json-5925f5b.log`）

- 包：44 通过，6 无测试文件，0 失败。
- 顶层测试：2199 通过，46 跳过，0 失败；子测试：1566 通过，1 跳过。
- 47 个跳过全部有原因，没有一个是为通过而跳过：辅助子进程入口 16 个；需要显式提供真实调试适配器、语言运行时或 IDE（LLDB、Delve、debugpy、Node、Python、IntelliJ）的 17 个；仅 Linux 的沙箱能力（bubblewrap、cgroup、PID 命名空间）4 个；仅度量或工具用途 3 个；需显式开启的实验 3 个；需要真实 Provider 端点的探针 2 个（**未配置，未运行**）；需要捕获的 Trace 根目录的回放 1 个；不适用的子用例 1 个。

### 5.3 指定的三项验证（`5925f5b`）

| 验证 | 结果 |
| --- | --- |
| Notes 投影回放 | exit 0，`TestR5FrozenReceiptProjection` 的 **103/103** 个逐请求子用例通过，0 失败 0 跳过 |
| Usage 解析回放 | exit 0，`TestStage2FrozenUsageParity` 断言恰好 **103** 个唯一请求 ID、逐条总量与缓存覆盖一致、聚合分母一致 |
| Anthropic Cache Policy × Reasoning Budget 组合 | exit 0，17 个顶层测试（含 `TestCombinedCacheAndReasoningAdmission`、`TestEngineAutoBudgetAdmission`、`TestEngineAdaptiveConfiguredOutputLimitRefusesWithoutMetering`）与 9 个子用例通过 |

### 5.4 独立负向与边界测试

- **验收探针**（以 `go test -overlay` 叠加，不进入工作树）：在 `5925f5b` 上 8 组共 42 个顶层测试全部通过，覆盖 CF-01 计量与结算 8、CF-02 缓存 9、缓存回退 Deadline 1、Effort 与预算 5、Effort 规划与不计量 7、DeepSeek 出口 5、文件编辑 6、评审费用告警 1。其中 Effort、预算、缓存 3 组在冻结候选上失败，CARBON-F01、FIA-01、FIA-02 由此发现；FIA-04、FIA-06 由复核会话报告，再在 `342b4b7` 的树上复现。
- **红绿复现** 9 对：F-01、F-03、F-04、F-05、CARBON-F01、FIA-01、FIA-02、FIA-04、FIA-06。方法：把修复提交的测试文件叠加到其父提交的产品树上运行（红），再在修复提交上运行（绿）；CARBON-F01 反过来，在修复提交的树上叠加未修复的 `effort_plan.go`（红）。
- **变异体** 20 个：16 个被杀死，3 个在 Runtime 层存活但同一变异在 Store 层被杀死（见 F-02），1 个构建失败、无效，已由等价变异体替代并被杀死。Effort 规划的 8 个变异体（按请求档位而非发送档位规划；显式或 Auto 的预算不足报成 Bad Request；Auto 不可用仍按 Auto 规划；Auto 忽略装得下的输出；运行 Token 或费用不削减预留；显式 `max_tokens` 超限被放行）全部被杀死。
- **命名回归测试** 65 个顶层测试（`named_tests.txt`）在 `5925f5b` 全部通过。

### 5.5 全部收据的分类（`RECEIPTS.tsv`，140 份）

| 退出码 | 数量 | 类别 |
| --- | --- | --- |
| 0 | 92 | 门禁、探针或观测通过 |
| 0 | 9 | 修复树上的回归测试（预期绿） |
| 0 | 3 | 变异体存活（见 F-02） |
| 1 | 9 | 未修复树上的复现（预期红） |
| 1 | 3 | 冻结候选上的验收探针发现缺陷 |
| 1 | 7 | 在其他树上做来源归因（该树有缺陷或没有该机制，预期红） |
| 1 | 16 | 变异体被杀死 |
| 1 | 1 | 变异体构建失败（无效） |

没有未解释的红色结果。

## 6. 非阻断观察与剩余风险

| ID | 来源 | 观察 | 处置 |
| --- | --- | --- | --- |
| O-01 | `main` | 完成调用在网络之前失败的请求按已发送结算，可重试错误每次尝试结算一次；`Spend.ModelRequests` 与 `Usage.Requests` 可能大于上游实际收到的请求数（FIA-08 已写入 ADR） | P3 Backlog（`TODO.md` 的 `CORE-FINAL-ACCEPTANCE-P3-OBS`），代码未改 |
| O-02 | `main` | 准入按估算、结算按上报，单个已准入请求可超出 Token 预算或费用上限，下一个请求被拒（FIA-07 已写入 ADR） | 记录；按估算准入的固有性质 |
| O-03 | `main` | 只陈述意图的最终回复在没有未完成义务时会结束运行；完成与否取决于宿主绑定的 Gate，不取决于文本 | 设计如此，记录 |
| O-04 | `main` | 作业 Gate 先于 Conversation 分支，Conversation 回合在自己的作业活动时不能结束；没有测试钉住这一组合 | P3 Backlog（同上） |
| O-05 | `main` | 两个子运行 Prompt 无条件点名工具：Explore 的 `lsp_*`、Worker 的 `note_write`；默认 Prompt 不点名任何工具 | P3 Backlog（同上） |
| O-06 | 候选（有文档） | Capability Registry 把 `start_task` 列为可能提供的工具，无委派授权的运行不会收到它 | 设计如此，记录 |
| O-07 | `main` | 删除或编辑 Note 只修正 Task State 块，早先的 `note_write` 调用与结果仍留在 Transcript 中；撤回与隐私删除走 Source Fence，有测试钉住 | Owner 策略问题（同上，`OWNER_CHECK`） |
| O-08 | `main` | 模型声明了 `reasoning.efforts` 时，Runtime 的贴合先于适配器 Alias：DeepSeek `xhigh` 对 `[low high max]` 发 `max`，未声明列表时发 `high` | 记录；契约问题 |
| O-09 | 候选，有意为之 | `main` 对 Legacy 模型 `output: 4096` 上的显式 `high` 会以 3072 的 Thinking Budget 发出；候选在准入前拒绝，因为显式与默认档位不再被降低。依赖 `main` 降档行为的配置，合并后会在首个请求前失败 | 合并说明事项 |
| O-10 | 候选 | 没有测试断言 Resume 索引行包含 `outcome_unknown` 作业；多文件 `apply_patch` 按文件发布并报告部分发布（ADR-0024 R7） | 记录 |
| O-11 | 本轮测试 | FIA-06 的测试无法区分该修复与「在 RequestID 判断之外评估告警」的变体（当前代码下行为相同）；FIA-01 有两个用例只断言失败、不断言原因（变异体与复核探针覆盖了原因） | 记录 |
| O-12 | 未验证 | 仅读代码或未执行：完成调用内的 Context 检查与取消的竞态、Provider Client 内 Panic、子运行预算、Loop 探针中的流式路径、真实 Provider 是否会上报超过 `max_tokens` 的输出 | `UNKNOWN` |
| O-13 | `main` | 模块 B 地图的两条线索未探测：`assess` 不对候选自身 Scope 调用 `VisibleTo`；读者自己的最新结果选择不带 Observation Scope。两处代码自 `main` 起逐字节未变，不在整合差异内；读者自己的结果带 Fingerprint（含 Worktree），跨工作区情形有测试与变异体钉住 | 不重开 |
| O-14 | `main`（范围外） | Desktop `4a6c2f3` 的后端对 Core `main` 和候选都无法构建：`internal/backend/lsp.go:40` 期望 `LSPStatus`，Core 返回 `[]LSPServerStatus`。`runtime/lsp.go` 在 `b21049c`、`342b4b7`、`5925f5b` 逐字节相同。本轮只读了实施者的两份收据，未重建 Desktop，未触碰其仓库 | Desktop 负责人的独立跨仓事项；`TODO.md` 已有 `DESKTOP-LSP-COMPAT-001`（非本轮登记，其修复分支本轮未核验） |

剩余风险：

1. **真实模型行为未知**。工程测试全绿不证明 Agent 能力提高；默认 Prompt 变短、Effort 规划、缓存标记对成功率、Token 与费用的实际影响没有数据。
2. **Effort 规划是本轮缺陷的集中地**：`342b4b7` 自带门禁全绿却有 4 个缺陷，同一文件一天内被 4 个提交修改。它现在有 8 个被杀死的变异体和两级测试，但仍是外部复核最该看的地方。
3. **平台覆盖**：只在 darwin/arm64 运行；仅 Linux 的沙箱测试被跳过；真实调试适配器与真实 Provider 探针未运行。
4. **合并后的可见行为变化**（都是有意的，合并说明需要写明）：Legacy 模型上显式与默认 Effort 不再被降档（O-09）；DeepSeek `xhigh` 发 `high`；默认 Prompt 被替换；费用上限按最高输入费率准入，可能比 `main` 更早拒绝；缓存标记默认关闭。

## 7. 保护对象核验（审核结束时）

- `main` 引用 `b21049cee148d9273313de2eadd4e2ad29bc10a1`，未变。`LumenCortex-Core` 检出中的 ` M AGENTS.md` 在本轮开始前就存在，本轮未触碰。
- 实施者工作树 `HEAD c6324ab`、状态干净；Carbon 工作树 `HEAD 20c5f6e`、状态干净。
- 正式 TB2 Cohort `bench/evidence/cognitive-core-v1-tb2-minimal-formal-20261123/`：两项回放能读到的 353 个文件（用量台账、会话数据库及其 WAL/SHM、请求 Trace）的清单摘要 `513e8b79c34de6a3211dfbe3fba070249f6ea7aef8704985976706515501eb45`，在首轮回放前后、修复后回放前后、最终头门禁后与封存时共 6 次快照完全相同。清单含每个文件的 SHA-256、大小与修改时间，这些路径下新增、删除或改写任何文件都会改变该摘要。
- 指向审核提交的 Tag 0 个；包含 `5925f5b` 的远端分支 0 个。未 Push、未 Merge `main`、未 Release。
- 本轮新建：审核分支与工作树；辅助工作树 `wt/core-final-independent-acceptance-20261125-base`（Detached、干净，用于在其他提交上跑红绿与归因，无分支，可用 `git worktree remove` 移除）；证据目录；工作区 `TODO.md` 的两条登记（见第 0 节）。

## 8. 证据与 SHA256SUMS

证据目录 `bench/evidence/core-final-independent-acceptance-20261125/`，在其中执行 `shasum -a 256 -c SHA256SUMS`。

| 项 | 值 |
| --- | --- |
| `SHA256SUMS` 自身的 SHA-256 | `fb3d739c2f5c77a9926d653df8a7b19e81ea607e9e5b10468e8a5bdd2b328249` |
| 条目数 | 459（目录中除清单自身外的全部文件；封存时 459/459 匹配） |
| `FINDINGS.json` | `57f96d7ea98dac4b02c5cc817c74e7d90b8cb696ca9375880456917a0f66020a` |
| `RECEIPTS.tsv` | `041f75b995c06b82331ad73369f429d05e8602e39702a142f103dd31a80dd5c2` |
| `MODEL_IDENTITY.txt` | `d960a7f80bc2ea27966949c6f9039b5f2c892239f0bb55b792e694bad3874cdc` |
| `gate.py`（131 份收据中的 `runner_sha256`；最早 9 份由 `gate.v1.py` 产生，无此字段） | `b81d3fa42daf44eeaa37fa4eee6474c0db2d44542fcd8f3ecd9cab1342741510` |

目录内容：`logs/`（140 份收据及其日志、6 份 Cohort 清单快照、1 份首轮回放前的输入哈希）、`probes/`（验收探针源码、Overlay、变异体、红绿所用的参考文件）、`verification/`（2 份只读地图、6 份复核报告原文及复核会话自己的探针与日志）、`pending/`（两份文档补丁的工作稿，以提交为准，其中 FIA-03 的工作稿与最终提交不同）、以及全部脚本。本报告由 `5925f5b` 之后的一个提交加入，该提交只新增本文件，可用 `git diff --stat 5925f5b HEAD` 核对；`docs` 包只嵌入 `lumencortex.schema.json`，因此它不改变任何 Go 构建或测试输入，`5925f5b` 上的门禁结果对它成立。

## 9. 给下一位独立复核者的最小路径

1. `git -C wt/core-final-independent-acceptance-20261125 log --oneline c6324ab..HEAD`：11 个提交，其中 1 个来自 Carbon、9 个来自本轮、1 个是本报告。
2. 产品代码只有两个文件：`git diff c6324ab 5925f5b -- internal/agent/effort_plan.go internal/agent/verifygate.go`（+71 / −37 与 +3 / −0）。
3. 红绿：在各修复的父提交产品树上叠加该修复的测试文件，应失败；在修复提交上应通过。

   | Finding | 父 → 修复 | 包 | 测试 |
   | --- | --- | --- | --- |
   | FIA-02 | `20c5f6e` → `75f01ad` | `internal/agent` | `TestPlanEffortOutputForLegacyBudgets`、`TestRunBudgetThatCannotHoldTheEffortIsABudgetStop` |
   | FIA-01 | `75f01ad` → `08efc33` | `internal/agent`、`provider/anthropic` | `TestPlanEffortOutputForLegacyBudgets`、`TestEngineLegacyEffortOutsideTheListIsFitted` |
   | FIA-04 | `08efc33` → `bb9e0c3` | `internal/agent`、`provider/anthropic` | `TestPlanAutoEffortWithNoListedLevelUnderTheCeilingSendsNoReasoning`、`TestEngineLegacyAutoWithoutAListedLevelSendsNoReasoning` |
   | FIA-06 | `53bfab3` → `f265c4d` | `internal/agent` | `TestBudgetCostWarningIsReportedWhenTheReviewMakesItDue` |

4. 文档提交 `8da710c`、`53bfab3`、`b371fd2`、`8751e23`、`5925f5b` 只改 `docs/adr/0019-execution-runtime.md`；对照代码读第 6、7 节即可。第 3.5 节列出了三条提交说明中不准确的句子。
5. 建议重点：`effort_plan.go` 中 `planEffortOutput`、`planAutoEffort`、`runBudgetCap` 的分支是否还有本轮没想到的配置组合。

## 10. 实际执行的模型

来源是各会话 Transcript 的元数据（`MODEL_IDENTITY.txt`）；`combo/…` 是本地网关路由上报的模型 ID，其背后的上游 Checkpoint 本轮无法证明。

| 会话 | 上报模型 | 角色 |
| --- | --- | --- |
| 主会话 | `local-anthropic/claude-fable-5-2` | 验收审核、探针、门禁、FIA-01 至 FIA-08 的修复、本报告 |
| AgentIntelMap、CognitiveCoreMap | `local/combo/deepseek-v4.1-flash` | 只读地图（线索，不作裁决） |
| FiaFixVerifier、Fia04Verifier、Fia06Verifier、Fia0708Verifier | `local-anthropic/combo/claude-opus-5-5` | 只读复核 |
| Fia05Verifier | `local/combo/deepseek-v4.1-flash` | 只读复核 |

这些是审核工具自身的会话，不是模型评测：被测 Core 没有向任何模型端点发请求。

独立性披露：模块 B 中 Notes 回执部分所依赖的 `TestFableProbe*` 测试，来自更早一轮 R5 缓存前缀审核（证据目录 `r5-cache-prefix-fable-review-20261124`）。从命名看，那一轮的审核者与本会话上报的是同一模型家族；本会话没有编写它们，但它们不能算作来自另一个模型的独立证据。本轮对 Notes 的独立检查是 103/103 冻结回放、两个 Resume 变异体和代码阅读。
