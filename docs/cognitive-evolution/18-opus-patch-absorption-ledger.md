# 18 — Opus Phase 4 已验证补丁选择性吸收与来源清单

- **目的**：严格遵循 Phase 5 §5 规则——**禁止直接合并 `review/cognitive-eca-opus-76845f9` 审核分支**；逐项核实每个补丁的原始 Finding、源码差异、红绿独立验证证据与依赖关系，拆分混杂的代码与审核文档变更，按逻辑单元吸收至 Carbon 实施分支 `research/cognitive-eca`，并交回原审校者独立复验最终整合版本。
- **原审核分支（只读保留，零改动）**：`review/cognitive-eca-opus-76845f9` @ `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca-opus-review-76845f9`

---

## 1. `e2c3ad19` 到 `24f0c4af` 实际差异核实（Owner §5 必查项）

经 `git diff --stat e2c3ad19..24f0c4af` 直接核验：
- **变更文件数**：仅 **1 个新增文档文件**（0 行 Go 代码、0 行测试、0 行设计报告改动）：
  - `A docs/reviews/cognitive-evolution/opus-phase4/raw/final-verification.txt`（+73 行）
- **内容核实**：该文件记录了在 `e2c3ad19` 上对 `review/cognitive-eca-opus-76845f9` 运行 `gofmt`、`go vet ./internal/cogevo/...`、`go test -race -count=1 ./internal/cogevo/...`、全部 30 个离线 `TestOX*`、带 `ECAREVIEW_F1` 的 3 个 F1 测试（`TestOX03/07/24`）及 `EXP-010 -f1` 重跑零差异的最终验证日志。
- **结论**：代码级最终状态冻结于 `848a86aa`（`e2c3ad19` 仅在 `FINDING_LEDGER.md` 与 `DESIGN_FREEZE_RECOMMENDATION.md` 记录 `OPUS-ECA-39/40` 关闭与 `timeout_sec`/`mode` 权衡说明）。

---

## 2. 逐提交审计、拆分与吸收裁决表

> 注：所有审核专属文件（`docs/reviews/cognitive-evolution/opus-phase4/**` 与 `internal/cogevo/ecareview/**`）**绝不吸收**进 `research/cognitive-eca`；原提交中混杂文档与代码的（如 `848a86aa`）已严格拆分，仅抽取逻辑代码单元并补入 Phase 5 自身回归测试。

| Opus 提交 SHA | 对应 Finding | 涉及源码文件（拆分后） | 独立红绿证据 | Phase 5 处置 | 依赖与 Phase 5 演进说明 |
|---|---|---|---|---|---|
| `d13d0e9c` | `OPUS-ECA-02`（UTF-8 大小写折叠偏移） | `eca/l1_navigator.go` (`foldIndex`) | `raw/fix-red.txt` / `fix-green.txt`, EcaFixVerifier PASS | **选择性吸收** | 同步修复 Astra `P4-02` `case_fold_offsets` |
| `d13d0e9c` | `OPUS-ECA-04`（L2 冲突传播） | `eca/l2_epistemic.go` | 后续派生 `29→31/32→37/38` | **不逐行吸收，由 DF-2 唯一最小不动点替代** | 遵循 Owner §6 禁止叠加局部补丁 |
| `d13d0e9c` | `OPUS-ECA-05`（P1，`Obs` 定位符隐私） | `eca/l2_epistemic.go` | `raw/fix-red.txt` / `fix-green.txt`, EcaFixVerifier PASS | **选择性吸收并扩展** | Phase 5 在此基础上叠加会话级派生边下界（DF-2）与 `EvidenceSnapshot` 一致性（P0 `P4-06`） |
| `d13d0e9c` | `OPUS-ECA-07`（`reECAContract` 范围） | `eca/l3_metacog.go` (`reECARuntimeContract`, `editTools`) | `raw/ox07-f1.txt`, EcaFixVerifier PASS（0/261 F1 shell 误伤） | **选择性吸收** | 保留病因分类作描述/分层维度（DF-4） |
| `d13d0e9c` | `OPUS-ECA-10`（空来源 `LineageComplete`） | `eca/hint_channel.go` | `raw/fix-*.txt`, EcaFixVerifier PASS | **选择性吸收并扩展** | 叠加 Astra `P4-08`：`HintID` 纳入来源/epoch/step，并补齐审计区分 |
| `8b59a1dd` | `OPUS-ECA-06`（L2 线性反边传播与 `evals`） | `eca/l2_epistemic.go` | `raw/ox06-*.txt`, EcaFixVerifier PASS | **设计思想吸收并融入 DF-2** | DF-2 唯一最小不动点每轮两趟线性工作队列传播 `O(n+L)`，如实计数 `evals` |
| `a9592ce8` + `5d66d8a6` | `OPUS-ECA-15` + `30`（P1，新生 candidate + 高危宿主门） | `eca/l4_learning.go` (`SchemaCandidate`, `repairRisk`, `reDestructiveRepair`) | `raw/ox15-*.txt`, EcaFixVerifier PASS on `30` | **选择性吸收并扩展** | 保留高危命令涵盖长选项 `rm`、`git checkout .`、`git restore`；叠加 Astra `P4-10/11/12` 修复 |
| `339b8c8f` | `OPUS-ECA-19`（单条越界不废整图） | `eca/l2_epistemic.go` | `raw/ox19-*.txt`, EcaFixVerifier PASS（残余 `25`） | **吸收并按 DF-2 升级为单调语义** | 解决 `OPUS-ECA-25`：越界条目评估前 8 子句（可 `Applicable`、不可 `Stale`），隐私对全子句合取 |
| `121173ca` + `5d66d8a6` + `f7af94ba` | `OPUS-ECA-01` + `28` + `33`（按索引分词最稀有词锚定） | `sessionlog/tokens.go` (`StreamSpans`), `eca/l1_navigator.go` (`rarestFirst`, `tokenAnchor`) | `raw/ox01-*.txt`, `ox31-35-*.txt`, EcaFixVerifier 60 万差分 0 偏差 | **完整选择性吸收** | 同步扩展为 DF-1 多片段投影 + 片段级 BM25 排序 |
| `2bf3d25c` + `f7af94ba` | `OPUS-ECA-23` + `34` + `35`（伙伴调用交换配对与防重叠歧义） | `eca/l1_navigator.go` (`pairExchanges`, `addCallHeads`) | `raw/ox23-green.txt`, `ox31-35-*.txt`, EcaFixVerifier PASS（F1 4,537/4,537 配对） | **完整选择性吸收** | 保留 CE-06 fail-closed 重复开放 CallID 处理 |
| `5d66d8a6` + `f7af94ba` | `OPUS-ECA-29` + `31` + `32`（L2 规则 a/b/c 级联） | `eca/l2_epistemic.go` | 已确认存在 `37`/`38`，转 DF-2 | **不吸收（明确取代）** | 由 DF-2 Knaster-Tarski 唯一最小不动点整体替代 |
| `ee085ad5` + `848a86aa` | `OPUS-ECA-39` + `40`（`sessionlog.ArgsLines` 任意深度参数排序） | `sessionlog/unit.go` (`ArgsLines`, `walkScalars`), `eca/l1_navigator.go` (`callHeadText`) | `raw/ox39-*.txt`, `raw/ox40-*.txt`, EcaFixVerifier PASS（F1 65→0 丢路径，20 万 `ArgsText` 一致） | **拆分代码吸收 + 专项加固 `timeout_sec`/`mode`（见 §3）** | 剔除 `848a86aa` 中的审核文档更改；叠加 Astra `P4-15` `io.EOF` 修复与下节限幅保护 |

---

## 3. 专项风险核查：`OPUS-ECA-40` 对 `timeout_sec` 与 `mode` 的省略问题（Owner §5 必查项）

### 3.1 问题复核
Opus `848a86aa` 将 `callHeadText` 的四档顺序调整为：`0: 短标识行 → 1: 长标识行（无单行上限）→ 2: 短非标识行 → 3: 长非标识行`，解决了 40 个短 `env` 行挤出长 `cmd` heredoc 的问题（`OPUS-ECA-40`）。但 EcaFixVerifier 在 F1 TB2 上测出该改动使 **70 个 `bash` 伙伴头部发生变化**（全为 `command > 512 B`），导致其中 **68 次 `timeout_sec`** 与 **5 次 `mode: background`** 被挤出 512 字节预算。Opus 注释中提到 F1 中这 68 次调用恰好无一超时，因此未登记缺陷。

### 3.2 为什么不能因为“冻结语料无超时案例”就默认安全
1. **解释语义缺失风险**：在真实长程编码或并发后台命令场景中，一条超过 512 字节的 `bash` heredoc / 构建脚本若因 `timeout_sec: 15` 超时（`context deadline exceeded` / exit 124）或以 `mode: background` 异步启动而产生截断输出，**`timeout_sec` 和 `mode` 正是解释该工具结果的核心执行语境**；
2. **语料偶然性不等于安全不变量**：F1 TB2 仅 258 个历史试验，缺乏高并发短超时或后台任务样本，不能外推为“长命令下永远不会隐藏超时/后台语义”。

### 3.3 Phase 5 最小确定性修复设计（保留 `OPUS-ECA-40` 全部收益且杜绝挤出）
在 `callHeadText` 中建立**显式执行控制元数据类** + **长标识行软预算上限**：
1. 保留 `identifyingArgs`（`path`, `file`, `file_path`, `filename`, `cmd`, `command`）；
2. 新增轻量 `executionContextArgs`（`timeout_sec`, `timeout`, `timeout_ms`, `mode`, `cwd`, `workdir`）作为 **Rank 1（紧随短标识行 Rank 0 之后、优先于长标识行 Rank 2）**，单行上限 $\le 64\text{ B}$；
3. 对 `Rank 2`（长标识行，如长 `command` heredoc）在渲染时施加 **保留安全余量**：先渲染全部短标识行（Rank 0）与短执行控制行（Rank 1，如 `timeout_sec: 15`, `mode: background`, `cwd: ...`，通常仅占 18–45 B），再将剩余全部预算（约 450–490 B）优先分配给长标识行（Rank 2），最后填充普通短/长非标识行（Rank 3/4）；
4. **效果验证**：
   - `OPUS-ECA-39`（嵌套 `apply_patch` `patches[i].path`）：Rank 0 零丢失；
   - `OPUS-ECA-40`（40 个短 `env` 行 + 长 `cmd` heredoc）：`env` 属于 Rank 3（普通短非标识），依然排在长 `cmd`（Rank 2）之后，**绝不挤出 `cmd`**；
   - **长 `bash` 命令（> 512 B）+ `timeout_sec: 15` / `mode: background`**：`timeout_sec` 与 `mode` 属于 Rank 1，**100% 稳定保留在 512 B 伙伴头部内**，同时 `cmd` 仍拥有 ~450 B 首部预览！

---

## 4. Phase 5 落地提交映射与实测验证

- **Commit A (`7f02c3a3`)**：吸收 `OPUS-ECA-01/02/23/28/33/34/35/39/40` 至 `sessionlog/tokens.go`、`sessionlog/unit.go` 与 `eca/l1_navigator.go`；在 `EXP-011` Part 1 中，`CORPUS-F1` TB2 全量 `76` 个含 `timeout_sec`/`mode`/`cwd` 的长调用里 **`70/76 (92.1%)`** 完整保留在 512 B 伙伴头内（其余 6 条位于长内联脚本体内部非顶层参数），且 `41/41` `#h:` 别名由 `StreamSpans` 100% 解析。
- **Commit B (`64c61a37`)**：吸收 `OPUS-ECA-05/19/25` 并以 `DF-2` Well-Founded Alternating Fixed Point 整体取代 `OPUS-ECA-29/31/32` 临时规则。
- **Commit C (`2ffd939b`)**：吸收 `OPUS-ECA-07`（`l3_metacog.go`）、`OPUS-ECA-10`（`hint_channel.go`）与 `OPUS-ECA-15/30`（`l4_learning.go`），并通过 `go test -race -count=1 ./internal/cogevo/...` 全绿验证。
- **未改审核分支保证**：`wt/cognitive-eca-opus-review-76845f9` 与 `review/cognitive-eca-opus-76845f9` 全程只读未改动。
