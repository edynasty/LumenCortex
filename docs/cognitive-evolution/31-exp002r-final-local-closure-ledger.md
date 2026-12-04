# EXP-002-R — Final Local Admission Closure 修复台账（`RV-01`、`RV-02` 与科学/测试收尾）

- **实施分支与工作树**：`fix/exp002r-final-local-closure`（`/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/exp002r-final-local-closure`）
- **冻结输入基线（只读未改）**：`fix/exp002r-stage1-astra-findings` @ Commit `d6ec6de509a65196fb64242b803097826068900f` / Tree `e0c6aa03f3da97ee90d469d9c7c9fa4ccc56cc1f`
- **代码修订完备 Commit / Tree**：`1f04ee6937b5498a47eb5d6aef33e2e68345888d` / `f8e6fc402a09e43b573de14b01aa674c110c1bcb`
- **代码 + v4 工件完备 Commit / Tree**：`97226f4a22d029501d470b4031851f72b9bf70a7` / `a740d5756d013fce7e28c8e2f9df3ea4a4049e0d`
- **只读审核输入来源（原样未改）**：
  - Neon 最终工程复验报告：`wt/exp002r-stage1-final-reverify-d6ec6de5/docs/reviews/cognitive-evolution/exp002r-stage1-final-reverify/FINAL_ENGINEERING_REVERIFICATION.md`
  - Carbon 科学回归复验报告：`wt/cognitive-eca-exp002r-regression-d6ec6de5/docs/reviews/cognitive-evolution/exp002r-stage1-scientific-regression-reverification/SCIENTIFIC_REGRESSION_REVERIFICATION.md` 与 `REGRESSION_CHECKLIST_LEDGER.md`
- **硬边界声明**：`EXP-002-R = NOT_READY`、`AllowPaidNetwork = false`、`NewAdmissionProxy` 对真实上游硬返回 `ErrUntrustedUpstream`、Stage 1 禁用恢复（`HTTP 403 RECOVERY_DISABLED`）、`ID-10 = PRODUCTION_BLOCKER_OPEN`、`COG-EXPERIENCE-STEP-DEADLOCK = OPEN`、生产集成 = `BLOCKED`。零真实 Provider 请求、零 `:18080`、零 Key 访问、零历史工件覆盖、**零自闭 Finding**、未合并/推送/发布。

---

## 1. 统一收尾修复台账（严禁自闭，均待 Astra & Carbon 独立定向复验）

| ID | 来源 | 严重性 / 类型 | 根因与基线缺陷 | 最小修复实现与精准提交 | RED → GREEN 证据与验证 | 仍不主张的边界 | 当前状态 |
|---|---|---|---|---|---|---|---|
| **`RV-01`** | Neon 工程复验 | 本地准入阻塞（快照恢复契约） | `RestoreForkSnapshotToArm` 仅复原文件并做基础哈希检查，未在创建目录/复制 `.git`/写入任何文件前校验当前可信运行环境指纹、未执行 `ValidateCompleteObservableHistory`（未拦截空/全零/错配环境指纹、半截工具调用轮、缺失 `tool_call_id` 结果、重复工具 ID），且篡改文件内容时可能先落盘副作用；模型可见工具 Schema 未独立加密绑定进快照身份。 | Commit **`7a1762c581dde9526acf98d7868a99e3ae0b90bb`**（Tree `cfe58c48dbd50fb0e99f878ad2be8934522e68cd`）：<br>1. `snapshot.go` 新增 `ToolSchemasSHA256` 绑定至 `ForkSnapshot`、`PreForkFullSnapshotHash` 与 `CanonicalLogicalSnapshotHash`（域标签 `exp002r.logical.v3\x00`）；<br>2. `RestoreForkSnapshotToArm` 最顶部调用 `validateSnapshotForRestore`，在任何 `os.MkdirAll`/`.git` 复制/文件写入前强校验源 `.git`、当前可信环境指纹匹配（拒空/全零/不同）、`ValidateCompleteObservableHistory`（完整轮、全结果、无重复 ID）及全部文件内容/全快照/逻辑哈希；<br>3. `rv01_closure_test.go` 覆盖全部 8 类正负例并断言 `os.Lstat(dst) == os.ErrNotExist` 零副作用。 | **RED**：[`rv01-red.txt`](experiments/EXP-002-R/final-local-closure/rv01-red.txt)（SHA-256 `26edf8a1...`，7/7 负例失败：02–07 静默返回 `nil`，08 残留 `must_not_be_created` 副作用）<br>**GREEN**：[`rv01-green.txt`](experiments/EXP-002-R/final-local-closure/rv01-green.txt)（SHA-256 `6c03fd14...`，`TestRV01_RestoreForkSnapshotContract` 8/8 PASS + 既有快照/目录回归全通过） | 仅锁定当前运行环境一致性与本地恢复前 fail-closed；不宣称跨解释器或跨平台快照可移植。 | **`CANDIDATE_FIXED_PENDING_ASTRA_CARBON`** |
| **`RV-02`** | Neon 工程复验 | 本地准入阻塞（报告账务与停机一致性） | `PairedForkRunReport` 未导出 `ProxyHalted`、`ProxyHaltReason`、`ProxyUncertainLockedTokens`、`ProxyUncertainLockedCostUSD`、`ProxyObservedOverrunTokens` 及 `ProxySettledEstCostUSD`，导致当上游回报用量超预留或触发持久停机时（如 Astra `MaxTokens=1000` / 两次 `237` 预留 / 两次 `600` 超报），报告侧可能只见 `ProxyTotalTokens = 0` 而缺失停机与锁定/超报上下文。 | Commit **`e9a53c5d509b78eeef9fc5f5f9914a7f4db27a3b`**（Tree `f0055b9c4b5cdbc5985131c7b5766fdce11179af`）：<br>1. `executor.go` 在 `PairedForkRunReport` 显式导出上述 6 个字段并升级 `SchemaVersion` 为 `exp002r-stage1-local-closure-v4`；<br>2. `ProxyObservedOverrunTokens` 严格仅累加账本 `ledgerOverrun` 条目的 `ObservedUsage.Total`，绝不混入 `ProxyTotalTokens` 或与 `ProxyUncertainLockedTokens` 双计；<br>3. `rv02_closure_test.go` 复现精确 `1000 / 2×237 / 2×600` 持久停机重载并校验报告全字段。 | **RED**：[`rv02-red.txt`](experiments/EXP-002-R/final-local-closure/rv02-red.txt)（SHA-256 `7f0ed8ae...`，编译期证明 `PairedForkRunReport` 缺失 5 个关键字段）<br>**GREEN**：[`rv02-green.txt`](experiments/EXP-002-R/final-local-closure/rv02-green.txt)（SHA-256 `902cadfb...`，`ProxyHalted=true`、`ProxyHaltReason=UPSTREAM_REPORTED_USAGE_EXCEEDS_RESERVATION`、`ProxyTotalTokens=0`、`ProxyUncertainLockedTokens=474`、`ProxyObservedOverrunTokens=1200`、`ActualCostStatus=UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`、`SupplierBillCapVerified=false`） | 仅解决本地代理到最终报告的状态与账务一致透传；**不替代**外部 Provider 最坏 Token 上界证明或供应商真实美元账单核实。 | **`CANDIDATE_FIXED_PENDING_ASTRA_CARBON`** |
| **`EXP002R-REG-DOC-01`** | Carbon 科学复验 | 非阻塞协议口径同步 | 协议与 G4 旧文将 $t^*$ 简述为“首次失败工具调用结束时刻”，与 `A01` 实际执行的“包含首次合格领域执行失败的完整公开工具调用轮结束时刻”存在文字滞后。 | Commit **`1f04ee6937b5498a47eb5d6aef33e2e68345888d`**（代码注释同步）+ 本轮文档提交同步 `EXP-002-R-cognitive-control-and-learning.md` §1.2 与 `STAGE1-OWNER-AUTHORIZATION-REQUEST.md` §3。 | `TestAstraPublicToolTurns` 8/8 子用例在 `-race` 下通过；协议、G4 与 `executor.go` 注释三处措辞 100% 对齐。 | 仅为口径同步，不改变既有已通过科学复验的统计设计。 | **`CANDIDATE_FIXED_PENDING_ASTRA_CARBON`** |
| **`EXP002R-REG-OBS-01`** | Carbon 科学复验 | 非阻塞模型可见工具描述同步 | `StandardOpenAITools` 的 `bash` 工具描述未告知模型 Stage 1 沙箱的单进程限制（无管道/后台/子进程/复合链），可能导致模型在真实试点中盲目使用 `cd /workspace && ...` 或管道浪费步数。 | Commit **`1f04ee6937b5498a47eb5d6aef33e2e68345888d`**：更新 `protocol_openai.go` 中 `bash` 工具及 `command` 参数描述（显式说明同进程多线程可用、无 `|`/`&`/`&&`/`;`/子进程、cwd 已在 `/workspace`）；新增 `protocol_sync_test.go` 校验工具描述与 `ToolSchemasSHA256` 敏感性；重跑生成 v4 双次 Mock E2E（`97226f4a`）。 | `TestProtocolSync_EXP002R_REG_OBS_01_SingleProcessBashDescription` PASS；`v4-a` / `v4-b` 双次重放 0 逻辑漂移且 `v3-vs-v4-diff.json` 透明记录 17/17 快照哈希预期变更。 | 三臂工具 Schema 100% 相同；不宣称模型在真实运行时永不违规，违规仍由内核沙箱拦截。 | **`CANDIDATE_FIXED_PENDING_ASTRA_CARBON`** |
| **`EXP002R-LIMIT-SINGLEPROC`** | Carbon 科学复验 & Astra A10 | 非阻塞工程边界登记 | Stage 1 Seatbelt 单进程策略须作为正式工程限制在主协议与 G4 中显式登记，防止后续被误用为通用多进程 Agent 沙箱证明。 | 本轮文档提交在 `EXP-002-R-cognitive-control-and-learning.md` §1.2 与 `STAGE1-OWNER-AUTHORIZATION-REQUEST.md` §5/§7 正式登记 `EXP002R-LIMIT-SINGLEPROC`。 | 文档、G4 与 `protocol_openai.go` 一致披露单进程边界及不可外推声明。 | 仅限 Stage 1 隔离工程试点使用；不宣称通用多进程隔离能力。 | **`CANDIDATE_FIXED_PENDING_ASTRA_CARBON`** |
| **测试启动屏障加固（`batch_d`）** | Neon 工程复验注记 | 本地测试稳定性加固 | `TestBatchD_S1F05_All20TasksInitialGoodWrongCheatTimeoutMatrix` 使用固定 `400ms` 硬编码超时阈值，在 `-race` + 高并发负载下有小概率落在启动边缘，且缺少显式“先确认 payload 已启动再触发超时”的启动屏障测试。 | Commit **`1f04ee6937b5498a47eb5d6aef33e2e68345888d`**：在 `batch_d_verifier_itt_test.go` 中将 20 题矩阵超时阈值调整为负载自适应 `max(600ms, 3*rGood.DurationMs)`（封顶 `2s` 对比 30s sleep，保留严苛超时边界）并新增 `TestBatchD_S1F05_DeterministicStartupBarrierTimeout`（先通过就绪文件屏障证明 payload 已启动，再取消并验证清理与零事后写入）。 | `TestBatchD_S1F05_All20TasksInitialGoodWrongCheatTimeoutMatrix`（7.74s）与 `TestBatchD_S1F05_DeterministicStartupBarrierTimeout`（0.08s）在 `-race` 下稳定 PASS。 | 不放宽任何正式 Verifier / Arm 生产超时参数或沙箱语义。 | **`CANDIDATE_FIXED_PENDING_ASTRA_CARBON`** |
| **外部 Provider 在线前置申请** | Owner §7 & Astra A14 | 外部阻塞前置（非本地代码补丁） | 真实 Sub2API 路由兼容性、实际模型路由溯源、Usage/真实账单对账、可信最坏 Token 上界依据与供应商侧费用约束无法通过本地 Mock 证明。 | 新增独立申请文档 [`PROVIDER-ONLINE-VALIDATION-REQUEST.md`](experiments/EXP-002-R/PROVIDER-ONLINE-VALIDATION-REQUEST.md)，显式拆分 6 大核验维度并强调“2 次成功调用不能自动证明所有未来请求最坏上界”。 | `NewAdmissionProxy` 维持返回 `ErrUntrustedUpstream`；`-mode=live` 实测退出码 1；0 次外部请求。 | **外部准入仍处于 `BLOCKED_PENDING_OWNER_AND_ONLINE_VALIDATION`**，绝不自封为已验证。 | **`OPEN_EXTERNAL_PREREQUISITE`** |

---

## 2. 本轮新增证据与工件清单（精确 SHA-256）

| 文件 | SHA-256 | 说明 |
|---|---|---|
| [`rv01-red.txt`](experiments/EXP-002-R/final-local-closure/rv01-red.txt) | `26edf8a1ab3abebc5fa96ef4e5175edd8c1f605846ec315e3b0e76796fdc98e1` | RV-01 修复前原始 RED 输出（7/7 负例失败） |
| [`rv01-green.txt`](experiments/EXP-002-R/final-local-closure/rv01-green.txt) | `6c03fd1494a4fb63533859c994832c7535d294ee8c1aeb575eb8e51abe760cf5` | RV-01 修复后 `-race` GREEN 输出（8/8 PASS） |
| [`rv02-red.txt`](experiments/EXP-002-R/final-local-closure/rv02-red.txt) | `7f0ed8aeabea4e8a956a5894a6a1092d153b6a3a04e49c19188508e12fc6ebc3` | RV-02 修复前编译期 RED 输出 |
| [`rv02-green.txt`](experiments/EXP-002-R/final-local-closure/rv02-green.txt) | `902cadfb4218d9e621926d6bf6eea8db3103856bcb0bd65f29c0cfc7cdab8921` | RV-02 修复后 `-race` GREEN 输出 |
| [`stage1-mock-e2e-v4-a.json`](experiments/EXP-002-R/final-local-closure/stage1-mock-e2e-v4-a.json) | `0bab5321b81dde23251d5731b4872f9d457c42e3f5ab3a8772d1f4f055827d1e` | v4 20 题 Mock E2E 独立运行 A（136,338 B） |
| [`stage1-mock-e2e-v4-b.json`](experiments/EXP-002-R/final-local-closure/stage1-mock-e2e-v4-b.json) | `42364e98b657ccc50b023f13a7da71c8af9e194fe22f4d54cc643d40975fa835` | v4 20 题 Mock E2E 独立运行 B（136,338 B；去 `effectiveTimeMs` 后与 A 全等） |
| [`v3-vs-v4-diff.json`](experiments/EXP-002-R/final-local-closure/v3-vs-v4-diff.json) | `0e501f7455e58b67dc1d7b650778bed631b78b435a405aa111e1740edca16fc5` | `compare_replays.py` 生成的 v3 vs v4 逐题与计量对比（20/17/3/246/293,869 全不变；ws=0/conv=0/full=17/logical=17） |

> 完整定向复验入口与一键复现命令见 [`32-exp002r-final-local-closure-handoff.md`](32-exp002r-final-local-closure-handoff.md)。

---

## 3. Opus 最终系统审查补注（2026-12-04，`OPUS-FINAL-SYS-01`）

本台账第 1 节最后一行只登记了**外部**在线前置。Opus 最终系统审查（`ae94b2b9`）核实，真实上游运行路径在代码中尚不存在（`NewAdmissionProxy` 无条件拒绝；计量契约只有 `loopback-fixture-v1`/`research-mock-v1`；代理仅明文 HTTP、无认证头；runner 无 live 模式）。因此补登一项**本地**前置：

| ID | 来源 | 分类 | 内容 | 当前状态 |
|---|---|---|---|---|
| **`OPUS-FINAL-SYS-01`** | Opus 最终系统审查 | 本地前置（`BLOCKS_STAGE1_LIVE`） | Stage 1 live 路径（真实计量契约版本、带认证 TLS 传输、执行器 live 模式与 Key 处理、持久账本）作为独立差异实现并经独立审核；G4 签字绑定该提交 SHA。按 Owner D-3，live 路径还须给出可信成本上界依据（本地护栏 + 事后对账不算）。 | **`OPEN_LOCAL_PREREQUISITE`**（本轮不实现 live 路径；本地准入修复与处置见 [33](33-exp002r-opus-final-findings-disposition-ledger.md)） |
