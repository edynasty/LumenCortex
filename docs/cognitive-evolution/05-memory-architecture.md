# 05 — L1：原始经历与双路按需证据导航架构（Episodic Evidence & Two-Lane On-Demand Navigation）

- **状态**：`PHASE5_CONVERGED_CANDIDATE`（`DF-1` 实施范围；架构原则 #1/#6/#7 已由 Owner 冻结，具体参数与索引形态不提前冻结；待 Opus 5.5 xhigh + Astra 6.1 独立复验）
- **原型代码**：[`internal/cogevo/eca/l1_navigator.go`](../../internal/cogevo/eca/l1_navigator.go)、[`internal/cogevo/sessionlog/tokens.go`](../../internal/cogevo/sessionlog/tokens.go)、[`internal/cogevo/sessionlog/unit.go`](../../internal/cogevo/sessionlog/unit.go)
- **对应实验**：`EXP-001`、`EXP-006`、`EXP-010`（Phase 4 冻结快照）、[`EXP-011`](experiments/EXP-011-phase5-convergence-validation.md) Part 1（Phase 5 收敛验证，[`exp011-results.json`](experiments/EXP-011/results/exp011-results.json)）

---

## 1. 理论基础与 Owner 冻结原则

1. **编码特异性原理（Tulving & Thomson 1973）**：原始工具调用参数、错误堆栈与标识符保留了最高保真的检索线索；有损摘要不可逆丢失诊断上下文。
2. **Session Store 唯一原始历史权威（Owner 冻结原则 #6；`ADR-0018/0023`）**：`session_messages`、`journal`、`source_fences` 是唯一权威；L1 内存索引仅为可随时丢弃重建的派生视图，**不可变历史语义绝不阻碍 `PurgeSession` 与来源撤销**。
3. **七阶段端到端可读性原则（Owner §7 & Astra `CE-03`）**：检索命中（`Located`）不等于模型在 4 KiB 有界视窗内真正读到关键信息（`Shown`），也不等于模型正确解读或完成验证；L1 必须逐阶段度量 `Query → Retrieve → Rank → Authorize → Read → Interpret → Verify`，严禁将单一步骤的局部保留率包装为端到端检索成功率。

---

## 2. 真实问题（Phase 4 双审暴露的核心缺陷与 Phase 5 修订）

1. **长工具输出命中 ≠ 可见 & Phase 4 `362/403` 根因澄清（`CE-03`、`OPUS-ECA-33`、Astra `P4-01/02`）**：
   - 在 `CORPUS-F1` TB2 全量 **`11,376`** 个单元中，`>4 KiB` 共 `659` 个，`>5 KiB` 共 `521` 个，其中尾段存在头部未出现特征词的预选单元共 **`403`** 个（`287 result / 96 call / 20 assistant`）。
   - Phase 4 曾报告 `362/403 (89.8%)` 并将其误归因为“跨 >4 KiB 多片段分散”。Phase 5 吸收 Opus `OPUS-ECA-33`（`StreamSpans`）并在 `EXP-011` 中实测证实：这 `41` 个缺失项**100% 是 `TokensCode` 生成的 `#h:` 虚拟十六进制别名**（`362` 字面词 + `41` `#h:` 虚拟词 = `403`）！改用 `StreamSpans` 做词法锚点定位后，字面词保留率 `362/362 (100%)`，`#h:` 别名解析保留率 `41/41 (100%)`，全量预选集保留率 `403/403 (100%)`；同时新增多片段投影应对真正相距 `>4 KiB` 的多词锚点。
2. **整消息 BM25 长度惩罚淹没长日志（`OPUS-ECA-20` / `DF-1`）**：超过 4 KiB 的长构建/测试日志即使命中全部查询词，整单元 BM25 也会将其排在短噪声单元之后。Phase 5 在 `NavIndex` 引入统一词表/IDF 空间的重叠段落索引 `buildPassageIndex`（`2048 B` 窗、`1024 B` 步长），与单元分数取最大归并，`EXP-011` 50 例 40 KiB 长日志对抗 10 个短干扰项取得 **`50/50 (100%)`** Top-1。
3. **工具调用↔结果成对返回与长命令参数头保留（`OPUS-ECA-23/34/39/40`）**：
   - `pairExchanges` 对同一 `(session, callID)` 并发重复打开 fail-closed（`OPUS-ECA-34`）；
   - `callHeadText` 吸收 Opus 嵌套标量展平与路径/环境优先策略（`OPUS-ECA-39`），并针对 Owner §5 指出的 `OPUS-ECA-40` 取舍，在长命令前优先保留短执行上下文键（`timeout_sec` / `timeout` / `timeout_ms` / `mode` / `cwd` / `workdir`，$\le 64\text{ B}$）。在 `CORPUS-F1` TB2 全量 `1,416` 个 `>512 B` 的真实调用中，含 `timeout_sec`/`mode`/`cwd` 的 `76` 条里 **`70/76 (92.1%)`** 完整保留在 512 B 伙伴头内（剩余 6 条位于超长内联脚本体内部而非顶层参数）。
4. **代际单调性与权威实时读取（Astra `P4-03`）**：
   - `Rebuild` 采用原子 CAS 强制 `epoch > current.epoch`，并发延迟的旧代际重建绝不回滚新围栏；
   - `Navigate` 在交付阶段通过 `readAuthoritativeText` 实时读取底层权威会话/Store 文本（若被修订或删除立即生效），而非回显索引构建时的陈旧副本。
5. **字节计数、UTF-8 与 `decodeJSONLossless` 严密性（Astra `P4-02/15`）**：
   - `ProjectBoundedRead` 使用 `cutUTF8Head` / `cutUTF8Span` 保证输出恒为合法 UTF-8，且 `OmittedBytes == len(full) - len(shown)` 逐字节精确；
   - `decodeJSONLossless` 校验尾随 token 必须为 `errors.Is(err, io.EOF)`，拒绝尾随垃圾字段。
6. **两路并行取代无生产者的 Tier 1 线索（`DF-1` / `OPUS-ECA-02`）**：原 Tier 1 `DiagnosticCueEntry` 在运行时无生产者，且多路预算互相挤压；`DF-1` 将其默认关闭（`EnableDeprecatedTier1Cues: false`），收敛为 **Threads（概览） + Raw（精确原文 + 成对伙伴头）** 两路并行导航，并将总返回字节（主片段 + 伙伴头）严格约束在 `PageReadLimitBytes (4096 B)` 内。

---

## 3. 形式化定义与核心算法

### 3.1 两路并行导航（`DF-1`）
给定查询 $q$、围栏代际 $e$ 与实时授权谓词 $\mathcal{A}_e: \text{SessionID} \to \{\top,\bot\}$：
1. **Lane A — Thread Overview (`Threads`)**：复用 `threadctx.Recall` 检索 `Goal / Brief / Notes / Final`，服务主题与跨会话宏观意图定位；
2. **Lane B — Exact Raw Evidence (`Raw`)**：在统一 IDF 空间内联合检索原始消息单元索引与 `2048 B / 1024 B` 重叠段落索引，按父单元去重取最高分，经 `g.fenced` 与 $\mathcal{A}_e$ 双重授权后，调用 `readAuthoritativeText` 读取最新原文，并在 `4096 B` 总预算内执行：
   - **伙伴头预留**（若存在无歧义 `call ↔ result` 伙伴，优先保留 `<= 512 B` 伙伴摘要）；
   - **稀有词优先多片段居中投影**（`rarestFirst` + `StreamSpans` + 最多 3 段分离锚点，总字节严格 $\le$ 剩余预算且 UTF-8 合法）。

### 3.2 `GitBlobSHA1` 范围边界（`URC-21`）
`GitBlobSHA1` 计算纯 Go 原始 Git 对象哈希 `sha1("blob " + len + "\0" + data)`，与 `git hash-object --no-filters` 逐字节一致。**明确声明**：它不支持 `.gitattributes` clean/EOL 过滤器，也不支持 SHA-256 Git 仓库，仅用于无 Git 容器的离线研究回退，不宣称等价替代生产 `internal/repository.FileBlobs`。

---

## 4. 安全不变量与计算成本

- **安全不变量**：(1) 实时授权不可旁路；(2) CAS 严格单调代际（绝不因旧重建回滚围栏）；(3) 权威实时读取（源文本被修改/删除后不返回旧快照）；(4) `OriginCognitiveHint` 由 `sessionlog.Extract` 原生跳过（绝不再索引认知提示）；(5) 内存受 `MaxMemoryBytes (128 MiB)` 保护，超限时优雅降级关闭原文路并保留线程路；(6) 不提前冻结持久化索引方案。
- **计算成本**：检索排序复杂度 $O(P + M \log M)$（`NavIndex` 段落索引约使单元数增 $\approx 1.3\times$，TB2 全量索引构建与 362 次端到端查询总耗时 $< 5\text{ s}$）；单条交付严格 $\le 4096\text{ B}$。

---

## 5. `EXP-011` Part 1 实证结果与诚实边界

完整数据见 [`exp011-results.json`](experiments/EXP-011/results/exp011-results.json)（SHA-256: `20ba8ea238d0500833ce0107197d30611eab440a989b230afb712c3d7fbdc48e`）：

| 审计维度 | 实测结果 | 说明与诚实边界 |
|---|---:|---|
| `CORPUS-F1` TB2 全量单元 / `>4KiB` / `>5KiB` / 预选尾词单元 | `11,376` / `659` / `521` / **`403`** | 预选分布：`287 result / 96 call / 20 assistant`（与 Astra `P4-01` 完全对齐） |
| 预选 403 拆分：字面词 vs `#h:` 虚拟十六进制别名 | `362` 字面 + **`41` `#h:`** | 彻底解释 Phase 4 `362/403` 缺口 |
| 局部视窗保留率（Head 4KiB vs Centered 4KiB） | `0.0%` vs **`100.0% (403/403)`** | 含 `362/362` 字面词 + `41/41` `StreamSpans` `#h:` 解析；**仅衡量 Read 阶段** |
| 七阶段端到端（362 字面尾词单 token 查全库 Top-8） | **`158/362` (43.6%) Top-8；`158/158` (100%) 授权/可见/定位精确** | 单 token 高频出现于多会话时 Top-8 会命中其它匹配会话；真实多词查询留待 `EXP-002-R` |
| 难负例拒检（`CE-04`） | 零交集 `0/5` 命中；部分交集 `CovAll>=0.80` `0/5` 命中 | 词法 BM25 对部分交集仍返回低覆盖候选，须附 `MatchedTerms/CovAll` 交模型判断 |
| `OPUS-ECA-20` 40 KiB 长日志 vs 10 短干扰项 Top-1 | **`50/50 (100%)`** | 段落级 BM25 彻底消除整文档长度淹没 |
| `OPUS-ECA-39/40` 真实长调用（`>512B` 且含 `timeout_sec`/`mode`/`cwd`）保留 | **`70/76 (92.1%)`**，UTF-8 `100%` | 其余 6 条位于长脚本体内部非顶层参数 |
| 字节精确会计 / CAS 单调与权威读 / `GitBlobSHA1` | **`PASS / PASS / PASS`** | `go test -race` 零竞态 |

---

## 6. 已知限制与尚未解决的问题

1. 词法检索无法处理零词汇交集的纯意译查询（`CE-04`）；
2. 单 token 常见词在多会话语料中存在 Top-8 拥挤（`158/362`），实际效用取决于模型构造的复合诊断查询（待 `EXP-002-R` 验证）；
3. 超大工作区（如 400 MB OMP 规模）在 128 MiB 预算下仍会降级关闭原文索引，未来若需磁盘索引须采用带密钥 HMAC 的可丢弃缓存，现阶段不提前冻结存储方案。
