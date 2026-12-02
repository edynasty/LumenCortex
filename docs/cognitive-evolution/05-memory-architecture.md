# 05 — L1：原始经历与三级认知导航架构（Episodic Evidence & Three-Tier Navigation）

- **状态**：`PROPOSED_PHASE4_CANDIDATE`（修订自 `ae33f58`，完整吸收 Astra `CE-03/04/13/15/16` 与 Carbon 审查意见）
- **原型代码**：`internal/cogevo/eca/l1_navigator.go`、`internal/cogevo/sessionlog/{unit,index,tokens}.go`
- **对应实验**：`EXP-001`、`EXP-006`、`EXP-010` Part 1

---

## 1. 理论基础（Theoretical Foundation）

L1 基于三项核心原则：
1. **编码特异性原理（Tulving & Thomson 1973）**：原始会话中工具调用、报错栈与代码标识符保留了最高保真的检索线索，有损摘要会不可逆丢失错误细节与命令参数；
2. **证据唯一权威（`ADR-0018 / 0023`）**：`Session Store`（`session_messages`、`journal`、`source_fences`）是唯一的原始历史权威，一切检索索引皆为可丢弃重建的派生视图，**不可变历史语义绝不得阻碍合法隐私删除（`PurgeSession`）或来源撤销（`Revoke`）**；
3. **端到端可读性原则（吸收 Astra `CE-03`）**：检索排序找到单元（`Located`）不等于模型在有界视图中真正读到证据（`Shown`），检索层必须对 `Query → Locate → Authorize → Read → Interpret → Verify` 全链路负责。

---

## 2. 真实问题（Real Problem）

1. **命中 ≠ 可见（`CE-03`）**：`sessionlog.Extract` 索引上限为 `64 KiB`，而生产 `runtime/transcript.go` 对单条消息投影截断为 **`4 KiB`**。我们在 `EXP-010` Part 1 对 `CORPUS-F1` TB2 的 403 条超过 4 KiB 的真实长工具输出实测表明，落在 4.6 KiB 之后的错误/标识符在传统头部 4 KiB 投影下的可见率为 **`0.0% (0/403)`**！
2. **并行调用定位冲突（`CE-03`）**：同一 assistant 消息发出多个并行工具调用时，旧 `Unit.Locator()` 均返回 `session#seq`；乱序返回时 `GranularitySession` 的 `LastSeq` 截断。
3. **大整数精度塌缩（`CE-15`）**：旧 `ArgsText/ResultText` 用 `float64` 解析 JSON，把 `9007199254740992` 与 `9007199254740993` 折叠成同一词项。
4. **扁平双路与永不融合的过度推论（`CE-16`）**：旧评估 `either@1` 拥有双首位机会而 `fused@1` 仅一次；且纯双路缺乏面向症状的轻索引头（Tier 1）。
5. **并发安全与存储过早冻结风险（`CE-13` / `D-02`）**：`evindex` 无密钥 `FNV-1a-64` 存在字典探测风险且写放大超标；而内存索引需防 fence 变更并发脏读及无界内存增长。

---

## 3. 形式化定义（Formal Definition）

### 3.1 三级认知导航层次（Three-Tier Cognitive Navigation）
给定查询 $q$ 与实时授权谓词 $\mathcal{A}_e: \text{SessionID} \to \{\top, \bot\}$（绑定当前围栏代际 $e$）：
1. **Tier 1 — 诊断线索头（Diagnostic Cues）**：轻量症状键控索引（`DiagnosticCueEntry{SchemaID, SymptomKey, WhenToRead, ProbeHint, SourceSessionIDs}`），用于高频已知故障的症状→探针快速跳转；
2. **Tier 2 — 线程概览（Thread Overview）**：复用 `threadctx.Recall` over `Goal / Brief / Notes / Final`，服务主题查询与跨会话宏观意图定位；
3. **Tier 3 — 精确原始证据（Exact Raw Evidence）**：代码分词消息级倒排索引，输出精确身份定位符 $\ell = \text{session}\#\text{first}-\text{last}@\text{ord}[\text{callID}]$，经实时授权后通过**居中 4 KiB 视窗**读取片段。

### 3.2 六步端到端管道契约
$$\text{Query}(q) \xrightarrow{\text{Locate}} \{\ell_i\} \xrightarrow{\text{Authorize}(\mathcal{A}_e)} \{\ell_i^{\text{auth}}\} \xrightarrow{\text{Read}(B=4096)} \{\text{View}_i\} \xrightarrow{\text{Interpret}} \langle \text{Shown}, \text{Trunc}, \text{Omitted}, \text{Unmatched} \rangle \xrightarrow{\text{Verify}} \mathbb{I}[\text{gold} \in \text{View}_i]$$

### 3.3 弃权/成本信号定义（吸收 `CE-04` 与 Carbon `S-5` 纠偏）
- 定义超额自信息得分 $S_{\text{info}}(q, u) = I_{\text{ex}}(q \cap u) \cdot \sqrt{I_{\text{ex}}(q \cap u) / (I_{\text{ex}}(q) + \varepsilon)}$，其中 $I_{\text{ex}}(t) = \max(0, \mathrm{idf}(t) - \lambda_{\rho_{\text{ceil}}})$；
- **严格边界声明**：无论 `cov-all` 还是 `ExcessInfoScore`，均**仅作为流量/展示成本门控与辅助诊断信号**，主动拉取结果应附带 `UnmatchedQueryTerms` 交由 LLM 语义判断，绝不宣称为“零幻觉可靠性保证”。

---

## 4. 核心算法（Core Algorithms）

1. **无损定位与编码（Commit 1 已修复）**：`decodeJSONLossless`（`json.Decoder.UseNumber()`）修复 `CE-15`；`Unit.ExactLocator()` 与 `maxSeq` 修复 `CE-03`；
2. **居中匹配视窗投影 `ProjectBoundedRead`（`l1_navigator.go:228-262`）**：当原始单元超过 `PageReadLimitBytes`（4 KiB）时，定位最长特异匹配词在原文中的字节偏移 `pos`，将 4 KiB 视窗起点置于 $\max(0, \text{pos} - B/3)$（并对齐 UTF-8 字符边界），同时返回 `Truncated`、`OmittedBytes` 与 `CenteredAroundAt`；
3. **不可变代际内存索引 `NavIndex`（`l1_navigator.go:63-163`）**：以 `atomic.Pointer[indexGeneration]` 发布完整构建后的不可变代际；每当 `PurgeSession` 或 `source_fences` 发生变更，递增 `FenceEpoch` 并原子替换或清空代际指针；若预估内存超过 `MaxMemoryBytes`，自动进入 `Degraded=true`（仅保留 Tier 1/2，显式宣告原文索引关闭，不崩溃、不越界）；
4. **纯 Go Git-Blob 兼容指纹 `GitBlobSHA1`（`l1_navigator.go:25-33`）**：纯内存计算 `sha1("blob " + len + "\0" + data)`，与 `git hash-object` 逐字节一致，为 `ID-08` 解除对外部 `git` 进程的硬依赖提供原型支撑。

---

## 5. 状态与数据结构（State & Data Structures）

- `NavIndex{cfg NavConfig, gen atomic.Pointer[indexGeneration]}`
- `indexGeneration{epoch uint64, degraded bool, estimatedBytes int64, rawIndex *sessionlog.Index, threads []threadctx.Thread, cues []DiagnosticCueEntry, fenced map[string]bool}`
- `LocatedEvidence{Tier, SessionID, ExactLocator, SeqRange, Score, ExcessInfoNats, CovAll, MatchedTerms, Authorized, FullTextBytes, ShownText, Truncated, OmittedBytes, CenteredAroundAt}`

---

## 6. 安全不变量（Safety Invariants）

1. **实时授权不可旁路**：索引命中仅是候选定位；`Navigate` 在读取任何文本前必调 `liveAuthorized(sessionID)`，拒绝任何新围栏或跨工作区会话；
2. **隐私删除优先于不可变历史**：`PurgeSession` 发生时立即重建/丢弃内存代际，且不写入生产持久化倒排表（暂不引入持久化索引，规避 `evindex` 无密钥 FNV64 与 SQLite freelist 残留风险）；
3. **无并发数据竞争**：通过不可变快照 + `atomic.Pointer` 保障高并发读与后台重建/吊销完全 `go test -race` 零竞态；
4. **明确不提前冻结存储方案（§5）**：当前优先研究按需内存索引，但保留外部 keyed-HMAC 可丢弃缓存文件作为超大工作区（>50K 单元）的未来备选方案，不在此阶段签死长期存储迁移。

---

## 7. 计算成本（Computational Cost）

- **内存占用**：实测估算约 $4 \times \text{TextBytes} + 128\text{B}/\text{unit}$（TB2 规模 $\approx 27\text{MB}$），受 `MaxMemoryBytes` 硬上限保护（默认 128 MiB）；
- **查询复杂度**：精确表述为 $O(P + M \log M)$（`sessionlog.Index.Search` 当前全量排序匹配单元，吸收 `CE-13` 纠偏，不再误宣称 $O(P + M \log k)$；后续若接入生产可替换为 Top-$k$ 最小堆）；
- **读取带宽**：单条原始证据严格有界于 `PageReadLimitBytes = 4096 B`。

---

## 8. 可证伪假设（Falsifiable Hypotheses）

- **H-L1-1（居中视窗可读性）**：在超过 4 KiB 的真实与合成长工具输出上，居中 4 KiB 视窗使匹配目标可见率较头部 4 KiB 截断提升 $\ge 70$ 个百分点。
- **H-L1-2（原子代际无竞态无泄漏）**：并发读与 fence epoch 切换压测下，`go test -race` 零竞态且 epoch 切换后被围栏会话泄漏率为 `0`。
- **H-L1-3（等字节端到端模型效用，待 `EXP-002-R`）**：在总返回字节严格相等条件下，三级导航在真实任务上优于单路摘要 `recall`；若仅在 `oracle@2` 占优而模型无法利用，则简化层级。

---

## 9. 实验结果（Experimental Results — `EXP-010` Part 1）

完整数据见 [exp010-results.json](experiments/EXP-010/results/exp010-results.json)：

| 测试集 | 样本数 | 理想 64 KiB 定位率（`EvLocated`） | 传统头部 4 KiB 可见率（`read_thread` 现状） | **ECA 居中 4 KiB 可见率** |
|---|---:|---:|---:|---:|
| 真实 `CORPUS-F1` TB2 长输出（$>5\text{KiB}$，尾段特征词） | 403 单元 | 100.0%（前提） | **0.0% (0/403)** | **89.8% (362/403)** |
| 新建合成长输出（32 KiB，针落 5–27 KiB） | 100 会话 | 100.0% (100/100) | **0.0% (0/100)** | **100.0% (100/100)** |

- **预算降级测试**：`MaxMemoryBytes=512` 时 `Degraded=true`、原文通道安全关闭、线程概览通道仍正常返回（`PASS`）；
- **并发竞态测试**：`TestL1ConcurrentFenceSwapRaceClean` 在 `go test -race` 下零竞态且切换后 0 泄漏（`PASS`）；
- **纯 Go Blob 校验**：`GitBlobSHA1("hello\n") == ce013625030ba8dba906f756967f9e9ca394464a`（`PASS`）。

---

## 10. 已知限制（Known Limitations）

1. 在 403 条真实 TB2 长输出中仍有 `10.2% (41/403)` 未被单锚点居中窗口捕获——当查询包含分散在相距 $>4\text{KiB}$ 的两个独立片段中的证据时，单一连续 4 KiB 窗无法同时包含两者；
2. 词法检索对零词汇交集的纯意译查询仍无能为力（`CE-04` / `TestLexicalRephrase`）；
3. 大工作区（如 400 MB OMP 规模，内存估算 ~507 MB）在 128 MiB 预算下会触发降级关闭，需结合滑窗最近会话策略或未来 keyed-HMAC 磁盘索引解决。

---

## 11. 尚未解决的问题（Open Problems）

1. **多片段分页（Multi-Span Excerpting）**：当一个长工具输出中多个匹配词相距 $>4\text{KiB}$ 时，是否应在 4 KiB 预算内拼装 2×2 KiB 双锚点视窗并标注中间省略行号？
2. **混合索引冷启动延迟**：在工作区首次打开且含数千会话时，如何与 Core 2.0 `Supervisor` 生命周期协同实现可取消的增量流式后台构建？
3. **融合与分路的等预算模型对照**：按 Astra `CE-16` 要求，在 `EXP-002-R` 中须在严格等总可见字节下比较分路呈现 vs 轻量重排融合。
