# 13 — Experiment methodology

- **Status:** PROPOSED (program rules). Date 2026-12-01. Applies to every experiment under `experiments/`.
- **Derived from:** what EXP-001 had to correct after the fact ([EXP-001](experiments/EXP-001-session-log-retrieval.md) §2), the benchmark pitfalls in [references/benchmarks-and-papers.md](references/benchmarks-and-papers.md) §5.5, and the workspace rules on paid runs and TB2.

## 1. Three levels of claim

| Level | Question | Typical instrument | May claim | May not claim |
|---|---|---|---|---|
| L1 Algorithm correctness | Does the code do what the design says? | Unit, property and counterexample tests | Invariants hold on the tested inputs | Anything about usefulness |
| L2 Cognitive mechanism | Does the mechanism find, rank, abstain, propagate or detect as intended on realistic data? | Offline replay over synthetic and real stored corpora, no model | Effect on retrieval/detection metrics for that corpus and query class | Task success, token savings in a real run, model behaviour |
| L3 Agent task benefit | Does a run with the mechanism do better than without? | Model in the loop, controlled arms, fixed tasks | Effect on success, turns, tokens, cost for that model and task set | Generality beyond them |

A design's status names its level: "EXPERIMENTALLY_SUPPORTED (L2)" is not "(L3)". No document may move a claim up a level without the experiment of that level.

## 2. Before running

Every experiment file states, before the first run against its test data:

1. hypotheses with falsifiers (what result would reject each);
2. arms, including the shipped baseline exactly as Core implements it and at least one ablation of the new mechanism;
3. corpora, how queries and gold labels are built, and the main validity threat of that construction;
4. fixed conditions: parameters, K, seeds, budgets; any parameter taken from literature is cited, any parameter chosen by us is chosen on a **dev split** that the test queries do not touch;
5. metrics, the statistical procedure and the comparison that decides each hypothesis;
6. the exact commands.

Changes after seeing results are allowed only as labelled revisions (R1, R2, …) with trigger and effect; a revision that adds a method is exploratory, never confirmatory. Queries and gold labels are never changed after a run except by a revision that fixes a defect in their construction; such a revision redraws them, keeps the superseded numbers on record, and re-states every conclusion they supported (EXP-001 R4). Post-hoc analyses are labelled as such (EXP-001 §7.10).

**Challenge review before building on a result.** Before a design adopts an experiment's conclusion, read a sample of the actual queries and gold items, not only the aggregates, and look for ways the numbers could favour the hypothesis: text no real user would type (runtime bookkeeping, IDs), a query class that only one source can produce, a candidate pool narrowed by a formatting accident. EXP-001 R4 came from this check: every TB2 error query carried the runtime's per-call deadline numbers.

## 3. Data

- **Synthetic corpora** isolate phenomena real data cannot label (paraphrase, cross-lingual, changed values); they are mechanism tests and never estimate real effectiveness.
- **Real corpora** are read from a frozen copy, never from `bench/evidence` or `~/.omp` directly ([CORPUS-F1](experiments/CORPUS-F1.md)): APFS clones of every file a loader reads (workspace databases, the trial `result.json` files above them, session transcripts) with modification times kept, made read-only, and a SHA-256 manifest the run script verifies before every run. A manifest cannot show a missing file, so a freeze is complete only when one harness run on the source and on the freeze gives identical tables (the first F1 manifest left out the `result.json` files, and the first run keyed every TB2 trial by its database hash, CORPUS-F1 §3). SQLite files open with `mode=ro&immutable=1`, which does not read a write-ahead log, so `corpus.LoadDB` refuses a database with a non-empty `-wal`; a freeze checkpoints such a database in its clone, never in place. **Never open an evidence database with a tool that can write:** the `sqlite3` shell without `-readonly` checkpoints the WAL into the main file and deletes it on close, which rewrote 7 benchmark evidence files on 2026-12-02 (CORPUS-F1 §2). Query texts and per-query rows may contain user or project content: they go to a `-private` directory outside the repository; only aggregates are committed. Raw transcripts are never copied into the repository.
- **Held-out tasks** provide abstention queries; a held-out task's sessions are removed from the evaluation corpus.
- **Known-item threat.** Queries sampled from the evidence text favour lexical methods. Report it with every result and pair it with a non-known-item class (synthetic paraphrase now; a model-written or user-logged query set later).
- **Strip runtime bookkeeping before mining queries.** Text the runtime adds to every tool result (deadline reports, receipts, framing) is never a query source; whether the index keeps it is a design choice to state (EXP-001 R4 drops the deadline report from both).
- **One random stream per query type**, derived from (seed, type), so that changing one type's candidate pool does not redraw the others.
- **Self-reference.** A corpus of this project's own agent sessions contains the sessions that design the experiment; exclude sessions written after a cut-off time and state the overlap. A cut-off on last-written time does not fix the corpus: a session created before it and resumed later drops out, so two runs of one commit read different sets (9 sessions by 2026-12-02, CORPUS-F1 §4). The freeze fixes the set.
- **Copied events.** A transcript can repeat another's events: a forked subagent repeats its parent's calls, and an OMP session resumed into a new file repeats every entry of its source with the same tool-call ids and content. An event belongs to the earliest session (replay order) that recorded it; copies are not new events, and sessions that share events are one lineage, which a replay treats as the session's own past (`corpus.Lineage`). **An id alone does not name an event:** TB2 providers reuse ids for independent calls (fixed probe ids; an upstream that derives the id from the call's name and arguments), so a copy is the same id with the same recorded call and result (EXP-008 §9 T3). Count the lineages and id collisions of every real corpus before splitting it: a lineage that straddles the split is dev/test leakage (EXP-008 §9 T1, EXP-003 T6). Containment-defined gold (EXP-001, EXP-006) is not affected, since every copy counts as gold.

## 4. Statistics and reporting

- Paired comparisons against the baseline on the same queries; 95% intervals by paired bootstrap over queries (2,000 resamples, resampling seeded per query type so adding a method does not move other methods' intervals).
- Report per corpus and per query class; never pool classes whose construction differs.
- **Several query draws.** With about 40 queries per class, a second draw moved MRR by up to 0.18 in EXP-001. Order two methods only on ≥ 3 independent draws (different seeds) and report the range and how many draws agree; a single draw is reported as such and differences below ~0.1 are not read from it.
- Report false positives as a first-class metric (no-answer queries), with a threshold **sweep** labelled descriptive unless the threshold was fixed on a dev split.
- Report cost with every quality number: bytes returned to the model, latency (mean and p95, machine and load stated), build time, memory.
- Report every arm, including the ones that lose, and keep failed hypotheses in the document with status REJECTED.

## 5. Reproducibility

- Record code revision (commit or the tree the research commit records), Go version, platform, seeds, arguments, and the corpus freeze the arguments name (its manifest hash is in [CORPUS-F1](experiments/CORPUS-F1.md)). Until 2026-12-02 `meta.json` held arguments and timestamps only, against this rule's earlier wording (SHA-256 of every input database): reports named their frozen commit, but no input was pinned, which is how the drift of CORPUS-F1 went unseen.
- Re-run at least one corpus per experiment and diff the tables; state what was reproduced and what differed.
- Committed aggregates live under `experiments/EXP-NNN/results/`; scripts that derive tables from them are committed next to the harness.

## 6. Runs with a model (L3)

- **No paid model run without an approved protocol and budget.** The protocol states tasks, arms, model and route, repetitions, concurrency, timeouts, stop conditions, and the expected number of requests; it is submitted to the Owner as part of a decision package and not started before approval.
- **Never touch formal TB2.** Cognitive experiments use their own task set and job IDs; they do not reuse, rerun or annotate formal TB2 runs, and they do not change shared runner, Docker or key settings.
- Reuse existing infrastructure and keys under the workspace rules; record request-level usage; unknown cost stays UNKNOWN.
- Log, per pushed or retrieved item, whether the model used it (cited its locator, read it, changed its next action), so L3 results can separate "retrieved" from "used".
- Task-level arms must include a no-mechanism arm and today's mechanism; a summary-only arm when a claim concerns raw vs derived memory.

## 7. Integrity rules

- Do not tune on test queries; do not change gold labels; do not drop failing cases.
- Do not quote an offline result as a task result.
- Do not quote one corpus's number as if it held for another (EXP-001 false-hit rates differ by corpus).
- An experiment can reject the design that motivated it; the design document is revised, not the experiment.

---

## 8. Phase 4 双审查强制方法学防线（响应 Astra `CE-01/02/04/05/06/08/10/14/16/18`）

经 Astra 独立审查与 Carbon 复核，以下九条硬规则自 Phase 4 起强制适用于全部认知演化离线与在线实验：

1. **历史已变异数据库诚实标注为 `UNVERIFIABLE`（`CE-01`）**：2026-12-02 事件中被 `sqlite3` 非只读打开触发 WAL checkpoint 重写的 7 份基准证据 DB，其事发前原始字节不可再独立复核；所有报告、清单与交接文档必须如实保留 `UNVERIFIABLE` 标签，**严禁伪造事后校验和、严禁改动或回写任何历史 TB2 产物或 Raw Reward**。今后访问任何 SQLite 证据库前一律强制 `mode=ro&immutable=1` 或只读 APFS 冻结克隆。
2. **血缘连通分量级切分与有序冻结清单（`CE-02`）**：在划分 dev/test 之前，必须按 `corpus.Lineage` 的**连通分量（整个派生树）**而非单会话做分组切分，杜绝跨 split 血缘泄漏；冻结清单除 SHA-256 外必须记录有序文件列表与原始 `mtime`。
3. **严格区分回顾性诊断（Retrospective Diagnostic）与前瞻性验证（Prospective Confirmation）（`CE-02` / `CE-18`）**：任何在已被先前实验（`EXP-001/003/005/006/008`）分析或调参过的 `CORPUS-F1` 语料上重新运行的指标（如 `EXP-010` Part 1/3），**只能标注为 `RETROSPECTIVE_DIAGNOSTIC`**；绝不可在观测 `test` 分割后调参并宣称独立验证通过！真正的前瞻性确认必须等待新语料或 `EXP-002-R` 独立运行。
4. **独立按类型 RNG 流（`CE-05`）**：多类型抽样测试器（如 `cmd/retrieval-exp`）严禁共用单个全局 `rand.Rand`；每种查询类型必须派生自确定性 `typeRNG(seed, tag)`，确保增删一种查询类型不扰动其他类型的抽样分布（已在 Commit `4feaf017` 修复）。
5. **跨会话模糊血缘默认闭环失败（Fail-Closed）（`CE-06`）**：当两个独立会话碰巧复用同一工具调用 ID 与等价内容导致归属存在歧义时，生产或高严谨对比模式须调用 `corpus.NewStrictLineage` / `Ambiguous(session, id)` 拒绝跨血缘引用，不得乐观猜测归属。
6. **无损 JSON 与严格批次/结果归因（`CE-08` / `CE-15`）**：解析日志中的大整数（如 64 位 ID / 雪花编号）强制使用 `json.Decoder.UseNumber()`；判定“先例解决”时必须要求成功调用处于严格后继批次（`Batch > failBatch`）且中间变更调用自身 `Outcome == OK`。
7. **合成基准边界声明（`CE-10` / §6）**：合成实验（如 `EXP-010` Part 2 的 800 个图用例、Part 5 的 20 场景与辛普森悖论仿真）**只证明算法不变量、契约一致性与数学反例成立**，严禁将其 100% 准确率作为真实生产有效性的证据。
8. **统计推断必须匹配聚类结构（`CE-04`）**：若多次观测共享少量底层先例（如 `EXP-008` TB2 40 条标注推送仅源自 12 个先例），Wilson 独立二项置信区间会低估真实方差；后续标注抽样与汇报须同时报告独立先例数、任务级/先例级聚类 bootstrap 区间与标注者一致性。
9. **硬请求上限与外部计费护栏先于在线运行（`CE-12` / `CE-14`）**：在线模型实验（`EXP-002-R`）启动前，必须在本地代理侧完成“达到请求上限即返回硬阻断（含重启后持久化拦截）且**绝不改动现有共享 Sub2API Key 的任何配额或属性**”的本地回环集成测试；在此之前协议一律保持 **`NOT_READY`**。

---

## 9. Phase 5 科学有效性防线增补（响应 Owner §§7–12、Opus 与 Astra Phase 4 双审）

1. **历史实验快照永不回写（`EXP-010` vs `EXP-011`）**：Phase 4 冻结工件 [`EXP-010/results/exp010-results.json`](experiments/EXP-010/results/exp010-results.json) 原样保留不动；Phase 5 全部修正与重测写入全新独立编号 [`EXP-011`](experiments/EXP-011-phase5-convergence-validation.md) 与 `EXP-011/results/exp011-results.json`，并在新报告中显式列出对 `EXP-010` 的勘误对照表。
2. **禁止隐蔽预选与分母混用（Owner §§7–8 / Astra `P4-01/07`）**：
   - L1 检索必须报告完整母体统计（`11,376 → 659 → 521 → 403`）、字面词 vs `#h:` 虚拟别名拆分（`362 vs 41`）以及七阶段端到端分阶段计数，不得把单一 Read 阶段保留率写成端到端检索成功率；
   - L3 完成接地必须同步报告全部四个正交群体（`all_rewarded`、`completed_status`、`model_claims_success`、`host_verified`）并附**任务级聚类 Bootstrap 95% 置信区间**，严禁把不同分母拼入同一张表格。
3. **等条件与总成本并列汇报（Owner §9 / `OPUS-ECA-11` / Astra `P4-09`）**：通道经济学必须同时报告**等条件无扰动**与**含旧通道 `ReceiptNotes` 扰动**两组结果，并同时呈现**总输入 USD 及相对基线倍数**、**边际 ΔUSD** 与**全段失配数 `AllSegmentMismatches`**，严禁脱离总成本单独放大边际倍数。
4. **九阶段学习归因不可跳级（Owner §10 / `OPUS-ECA-22`）**：必须区分片段闭合、假设结构化、参数槽替换、检索匹配、只读探针消歧、模型采纳、真实任务迁移、验证反馈、信念修订九个阶段；合成参数化与探针消歧通过绝不等于真实任务迁移。
5. **配对分叉（Paired-Fork）统计功效口径统一（`DF-8` / `OPUS-ECA-19/32` / `P4-14`）**：
   - 在线因果评估采用同任务状态快照出发的**配对三分支分叉（`inject_hint` / `silent_control` / `placebo_hint`）**，消除任务异质性方差；
   - 符号检验功效表必须采用精确**双侧 $\alpha=0.05$**（修正 Opus 报告文字写双侧、脚本算单侧的隐蔽不一致）；
   - 预算配置强制由单一权威 `BudgetConfig.Validate()` 校验精确乘积 `MaxRequests == ForkCount * BranchesPerFork * MaxStepsPerBranch`（消除 `720 vs 1080` 冲突）。
6. **独立验证与自验严格区分（Owner §4）**：本轮实现的全部修复与自测仅可标注为 **`CANDIDATE_FIXED_PENDING_INDEPENDENT_AUDIT`**，在双模型独立复验前严禁自闭。

---

## 10. Phase 6 实验有效性防线增补（响应 `P5-MEM-09`、`P5-L3-08/09`、`P5-L4-02`、`P5-LOOP-07/08/12`、`ADM-01..21`、`ORACLE-D`）

1. **历史冻结工件只读保护（`LD-29` / `ADM-20`）**：`EXP-010/results/`、`EXP-011/results/` 与 Phase 5 `EXP-002-R/offline-dry-run.json` 永不覆盖；Phase 6 修订测量写入独立路径 [`EXP-012/results/exp012-results.json`](experiments/EXP-012/results/exp012-results.json) 与 [`EXP-002-R/offline-dry-run-phase6.json`](experiments/EXP-002-R/offline-dry-run-phase6.json)（支持 `-fixed-timestamp` 字节级可复现）。
2. **禁止自证与空转验证（`ADM-15/16/17` / `P5-L4-02` / `F1-3`）**：
   - V1 必须使用行为级外部 Verifier 且同时测试正确补丁、**带答案字面量的错误补丁**、过期补丁与盲改补丁；
   - V2 必须构建真实前序会话并包含**未跟踪文件与 Git 历史双正对照**（检出 `DIRTY`）；
   - 授权检查必须包含真实拒绝用例（`auth=false → 0` 泄漏）；
   - L4 消歧评测严禁对单一模板循环复制，须使用异构多因套件并报告跨样例碰撞率；
   - 禁止在报告结构体中硬编码安全布尔字面量（如 `sharedSub2ApiKeyTouched: false`），所有计数必须来自运行期探针。
3. **无条件功效与对齐估计量（`P5-LOOP-08` / `P5-L3-08/09` / `ORACLE-D`）**：
   - 配对分叉样本量必须按随机分歧对数 $D \sim \text{Binomial}(N, r_{\text{disc}})$ 报告**无条件双侧精确功效**（`N=20` 仅 `9.9%` 工程试点，`N=120` 主对比 `83.34% >= 80%`）；
   - TB2 群体分析必须披露全部无奖会话（`72` 条）、动态测量 `host_verified`（`N/A`）并同时报告会话加权、任务均衡与任务内配对 `R0−R1` 差值；
   - 随机图测试必须将图生成 RNG 与顺序置换洗牌 RNG 分离（`ORACLE-D`），仿真对照必须使用同序列配对 RNG 并报告多种子分位区间（`F4-4`）。

