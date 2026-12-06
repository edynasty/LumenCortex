# 05 — L1：原始经历与双路按需证据导航架构（Phase 6 收敛版）

- **状态**：`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`（`DF-1` 实施范围；Phase 6 响应 `P5-MEM-01..09` 与 Astra `F1-1..8`；架构原则 #1/#6/#7 已由 Owner 冻结，具体排序参数与存储形态不提前冻结；待 Carbon & Astra 独立审核）
- **原型代码**：[`internal/cogevo/eca/l1_navigator.go`](../../internal/cogevo/eca/l1_navigator.go)、[`internal/cogevo/sessionlog/index.go`](../../internal/cogevo/sessionlog/index.go)、[`internal/cogevo/sessionlog/tokens.go`](../../internal/cogevo/sessionlog/tokens.go)、[`internal/cogevo/sessionlog/unit.go`](../../internal/cogevo/sessionlog/unit.go)
- **回归测试**：[`internal/cogevo/eca/l1_phase6_test.go`](../../internal/cogevo/eca/l1_phase6_test.go)、[`internal/cogevo/sessionlog/tokens_phase6_test.go`](../../internal/cogevo/sessionlog/tokens_phase6_test.go)

---

## 1. 理论基础与 Owner 冻结原则

1. **编码特异性原理（Tulving & Thomson 1973）**：原始工具调用参数、错误堆栈与标识符保留了最高保真的检索线索；有损摘要不可逆丢失诊断上下文。
2. **Session Store 唯一原始历史权威（Owner 冻结原则 #6；`ADR-0018/0023`）**：`session_messages`、`journal`、`source_fences` 是唯一权威；L1 内存索引仅为可随时丢弃重建的派生视图，**绝不缓存可绕过涂黑/删除的交付副本**。
3. **两阶段已知项检索 vs 七阶段真实端到端口径分离（`P5-MEM-09` / Astra `F1-1..4`）**：离线语料回放只能度量已知项的检索与局部裁剪（2-stage known-item retrieval + local window projection），绝不能与真实用户授权、模型解读（Interpret）和外部验证（Verify）混为一谈。

---

## 2. Phase 5 双审发现与 Phase 6 根因修复

| Finding ID | 原问题 | Phase 6 根因修复 |
|---|---|---|
| `P5-MEM-01`, `F1-5`, `OPUS-ECA-20` | `rawIndex` 与 `passageIndex` 为两套不兼容 IDF 空间经 `max` 合并（同短单元 `2.60` vs `5.96`）；且 Opus `TestOX20` 26 KB 长日志在全词距（`0..20,000 B`）仍排 `20/20` | 删除独立 `passageIndex`，在 `sessionlog.Index` 新增单一统一 IDF 空间的 `SearchDamped`：`dl <= avgLen` 保持精确标准 BM25（短单元分值与 `Search` 误差 `0`），`dl > avgLen` 采用连续单调对数阻尼 `1 + b*0.20*ln(dl/avgLen)`。结果：(a) 相同词集合下短聚焦单元仍稳胜冗长日志；(b) 长日志命中罕见词时在 `0..20,000 B` 全词距稳居 **Rank #1/20**（`TestPhase6L1_P5Mem01_UnifiedIDFAndOX20AllDistances`）；(c) 消除单日志 64 段落淹没槽位风险并节省约 50% 索引内存 |
| `P5-MEM-02` (**P1**) | 伙伴调用头从构建期缓存 `g.callHead` 或过期 `pu.Text` 返回，绕过 `readAuthoritativeText`，Store 涂黑或拒读后仍泄漏敏感文本 | 删除构建期 `callHead` 缓存；交付阶段通过 `readAuthoritativePartnerText` 实时调用权威读取。若 `SourceReader` 拒绝或返回涂黑版本，严格以权威结果为准，绝不回退陈旧 `pu.Text`（`TestPhase6L1_P5Mem02_PartnerHeadUsesAuthoritativeRead`） |
| `P5-MEM-03` | `readAuthoritativeText` 忽略 `u.Ordinal`，同条重复 `CallID` 返回首个兄弟调用文本 | 优先按 1-based `u.Ordinal` 定位 `m.ToolCalls[u.Ordinal-1]` 并核验 `CallID`（`TestPhase6L1_P5Mem03_AuthoritativeReadRespectsOrdinal`） |
| `P5-MEM-04` | `StreamSpans` 单数词元 span 尾边界包含 `'s'`/`'S'`，且删除两项 Opus `sessionlog` 回归测试 | 修正 `tokens.go` 单数 span 尾为 `wordAt[len(word)-1]`，并在 `tokens_phase6_test.go` 恢复 `StreamSpans` 与 `ArgsLines` 完整回归 |
| `P5-MEM-05` | 多片段 `OmittedBytes` 错把 `"\n...\n"` 分隔符计为已展示源字节（少算 10 B）；`FragmentCount` 用 `strings.Count` 易被源文本自身 `"\n...\n"` 欺骗（误报 201/507）；相邻片段插无效省略符 | 新增 `ProjectBoundedReadDetailed`：先合并重叠/相邻区间，严格仅累计源切片字节 `shownSrcBytes`（`omitted = len(text) - shownSrcBytes`），直接返回结构化段数 `emitted`（`TestPhase6L1_P5Mem05_MultiFragmentExactBytesAndCount`） |
| `P5-MEM-06` | `PageReadLimitBytes <= 512` 时未扣减伙伴头预算，总输出飙升至 `1024 B`/`812 B` | 伙伴上限无条件约束为 `min(PartnerReadBytes, PageReadLimitBytes/3)`（`<64 B` 时为 `0`），正文预算无条件取 `PageReadLimitBytes - len(partnerTxt)`（`TestPhase6L1_P5Mem06_SmallBudgetIncludesPartner`） |
| `P5-MEM-07` | Rank-1 `executionContextArgs` 无嵌套深度与数量限制，40 个嵌套 `jobs[].timeout/mode` 挤出 `cmd` | `sessionlog.ArgsLinesWithDepth` 透传 `topLevel bool`；Rank-1 仅提升顶层键且去重限额 `maxRank1ExecKeys = 3`（`TestPhase6L1_P5Mem07_NestedExecKeysDoNotCrowdCommand`） |
| `P5-MEM-08`, `P5-MEM-09`, `F1-1..4`, `L1-AUD-08` | 指标口径与实验命名不严谨 | 修正如下诚实口径：(a) 按真实 JSON 顶层参数键，在 `len(u.Text) > 512` 口径下保留率为 **`70/70 (100%)`**（旧 `70/76` 中 6 条非键子串误计实为 **4 条 `bash.command` + 1 条 `write_file.content` + 1 条 `note_write.text`**），在原始未反转义 JSON `len(tc.Arguments) > 512` 口径下为 **`79/79 (100%)`**（多出 9 条因 JSON 转义膨胀跨过 512B）；(b) `EXP-011` 预选 403 项中 41 个 `#h:` 十六进制前缀**全部首次出现于前 4 KiB 头部**，故全量头部保留率实为 **`41/403 (10.2%)`**（仅 362 字面项按构造为 `0/362`）；(c) Part 1 明确界定为 **2 阶段已知项检索 + 局部视窗投影**，并同时汇报单会话精确 `ExactLocator` 与 258 会话全库 `ExactLocator` 召回及 deny-case 零泄漏；(d) 词法无答案负例明确限定为词法代理（非语义无答案金标） |
| `L1-AUD-01..03`, `P6-ID10-01` (Phase 7) | `SourceReader==nil` 删行/缩减回退缓存或兄弟调用；`AuthoritativeUnitReader` 缺 `ordinal` 且跳过分级调用头；单窗口 `CenteredAroundAt` 未对齐 UTF-8；`NavIndex` 缺 `derived_origins` 传递围栏 | (1) `readAuthoritativeText` / `readAuthoritativePartnerText` 删行或 `Ordinal` 越界/失配严格 fail-closed 返回 `("", false)`；(2) `AuthoritativeUnitReader` 扩展签名为 `(sessionID, seq, ordinal, callID, kind)` 且 `SourceReader` 伙伴调用走 `rankRenderedCallHeadBounded` 保留 `edit_file` `path` / `patches[].path`；(3) 单窗口居中先对齐 `utf8.RuneStart`；(4) `NavIndex` 新增 `DerivedFrom` / `RebuildWithDerived` 与 `corpus.Session.ProvenanceSources` 传递围栏闭包 |

---

## 3. 核心算法与接口契约（两路并行，剔除无生产者 Tier 1）

1. **Lane A — Thread Overview (`Threads`)**：复用既有 `threadctx.Recall` 检索会话标题/目标/笔记/结语。
2. **Lane B — Exact Raw Evidence (`Raw`)**：
   - 在单一 `g.rawIndex` IDF 空间调用 `SearchDamped(query, TopK*4)`；
   - 经 `g.fenced` 与实时授权回调 `liveAuthorized` 双重检查（deny-case 强制剔除）；
   - 通过 `readAuthoritativeText` 与 `readAuthoritativePartnerText` 实时读取当前权威正文与伙伴调用头（支持 `Ordinal` 精确消歧，无构建期文本缓存）；
   - 在 `PageReadLimitBytes`（默认 4,096 B）总预算内无条件先分配有界伙伴头，再用 `ProjectBoundedReadDetailed` 做稀有词优先、多片段合并、UTF-8 合法、字节精确的正文投影。
3. **`GitBlobSHA1` 范围边界（`URC-21`）**：仅等价于 `git hash-object --no-filters`（raw SHA-1），不支持 `.gitattributes` clean filter 与 SHA-256 仓库，不可直接替代生产 `internal/repository.FileBlobs`。

---

## 4. 已接受边界与生产集成契约（`L1-AUD-04..06`, `IDEP-P5-1`）

- **已接受研究边界**：
  - `MaxUnitTextBytes = 64 KiB`（`L1-AUD-04`）：建索引时单单元上限 64 KiB 以防大日志撑爆内存索引，超过 64 KiB 处的独有词不进入倒排索引（`CORPUS-F1` 258 会话中 `>64 KiB` 工具结果为 0 条）；
  - `Rank-0` / 小预算权衡（`L1-AUD-05`）：为保留 `apply_patch` 多文件 `patches[].path`，Rank-0 不设深度上限；在极小预算（如 `300 B`）或 40+ 嵌套短路径极端形态下可能占满伙伴头配额；
  - `SearchDamped` 无邻近度项（`L1-AUD-06`）：在纯常见词查询且存在 $\ge 8$ 短单次命中干扰项时，30 KB 长日志需局部爆发 `burstTF >= 6` 方反超短干扰项，符合“排序参数不提前冻结”原则。
- **生产集成依赖（`IDEP-P5-1`）**：当前 `AuthoritativeUnitReader` 签名为 `(sessionID string, seq int64, ordinal int, callID string, kind sessionlog.Kind)`；生产接线需在 Core `session.Store` 侧暴露按 `(sessionID, seq, ordinal, callID)` 精确读取当前权威消息并结合 `SessionWithdrawn` + `derived_origins` 校验的单一只读接口。
- 历史 `EXP-010/results/`、`EXP-011/results/` 与 Phase 6 `EXP-012/results/exp012-results.json` 保持冻结原样不回写；Phase 7 修订重测数值记录于 `EXP-012/results/exp012-revised-phase7.json`。
