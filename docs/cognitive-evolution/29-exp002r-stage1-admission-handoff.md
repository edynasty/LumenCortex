# 29 — EXP-002-R Stage 1 最终准入修复双审定向复验交接包（Dual-Audit Targeted Re-Verification Handoff）

> [!CAUTION]
> **准入硬锁维持不变**：`EXP-002-R = NOT_READY` ｜ `AllowPaidNetwork = false` ｜ `ID-10 = PRODUCTION_BLOCKER_OPEN`（`IDEP-P5-2`）｜ `COG-EXPERIENCE-STEP-DEADLOCK = OPEN`（`IDEP-P5-5`）｜ 生产集成 = `BLOCKED`。
> **零自我关闭**：全部 Stage 1 修复项均处于 `CANDIDATE_FIXED_PENDING_TARGETED_AUDIT`，须由 **Astra 6.1** 与 **Gemini Carbon** 独立定向复验并签发结论。**0 次真实模型调用、0 次 `:18080` 连接、0 次 Sub2API Key 访问或修改、0 次 merge/push/release。**

---

## 1. 分支与精确锚点清单

| 项目 | 精确值 |
|---|---|
| **修复分支与隔离工作树** | `fix/exp002r-stage1-admission` ｜ `wt/exp002r-stage1-admission-fixes` |
| **输入冻结基线（只读未改）** | `research/eca-exp002r-readiness` @ `454253f663f0865b85023300c163af6533eb00ca`（Tree `54104590654971719b32080f2604de05dcd4d9a6`） |
| **代码与修订工件完备 Commit** | `ed98e95ca24d229c28c8f841de6307f6ec55dc37`（Tree `55d323d56f6096486ac498cfec63e4888d162c81`） |
| **跨边界变更检查（相对 `ae33f58`）** | `git diff --stat ae33f58..HEAD -- ':!internal/cogevo' ':!docs/cognitive-evolution'` **严格为空** |
| **冻结任务仓（未改动）** | `docs/cognitive-evolution/experiments/EXP-002-R/stage1-corpus/MANIFEST.sha256` = `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`（`123/123` PASS） |
| **新修订 20 题 Mock E2E 工件** | [`stage1-mock-e2e-drill-remediated.json`](experiments/EXP-002-R/stage1-mock-e2e-drill-remediated.json)（SHA-256 = `41b88575a4b2ce2889f7134ca1ae350687379920e8bf553f8fce986879603a9a`，`104,850` B，双次独立运行 `0` 逻辑漂移；**显式标注 `referenceFixtureDriven=true`，仅证工程链路，不证明模型认知收益**） |
| **旧冻结工件（100% 只读保留）** | `stage1-mock-e2e-drill.json`（`07385939…`）、`offline-dry-run-phase7.json`（`bb9577e6…`）、`offline-dry-run-phase6.json`（`a12d2a0d…`）、`offline-dry-run.json`（`9bc30c51…`）、`EXP-010/011/012` 均 **0 diff** |

---

## 2. 按批次完整提交索引（Batches 0–G）

| 批次 | Commit SHA | 覆盖 Finding ID | 核心变更文件 |
|---|---|---|---|
| **Batch 0** | `57ca15ae` | 全部双审 ID 登记 | [`28-exp002r-stage1-admission-remediation-ledger.md`](28-exp002r-stage1-admission-remediation-ledger.md) |
| **Batch A** | `d50bc079` | `S1-F01`, `S1-F07` | `internal/cogevo/exp002r/{snapshot.go,executor.go,batch_a_fork_test.go,executor_and_gates_test.go}` |
| **Batch B** | `5cf39496` | `EXP002R-ADM-01..04`, `S1-F03` | `internal/cogevo/exp002r/{protocol_openai.go,tools.go,executor.go,mock_provider.go,batch_b_protocol_test.go}` |
| **Batch C** | `bbd9c5ed` | `S1-F04` | `internal/cogevo/exp002r/{proxy.go,batch_c_budget_test.go,executor_and_gates_test.go}`, `internal/cogevo/cmd/exp002r-runner/main.go` |
| **Batch D** | `d22464ad` | `S1-F05`, `EXP002R-STAT-03` | `internal/cogevo/exp002r/{procgroup.go,corpus.go,tools.go,executor.go,batch_d_verifier_itt_test.go}` |
| **Batch E** | `baa26479` | `S1-F02` | `internal/cogevo/exp002r/{sandbox.go,tools.go,corpus.go,batch_d_verifier_itt_test.go,batch_e_sandbox_test.go}` |
| **Batch F** | `6361dbcf` | `S1-F07`（40 哈希漂移） | `internal/cogevo/exp002r/{snapshot.go,executor.go,batch_f_repro_test.go}` |
| **Batch G1** | `ed98e95c` | Owner §10 14 项故障矩阵 + 新 Mock E2E | `internal/cogevo/exp002r/batch_g_fault_matrix_test.go`, `docs/cognitive-evolution/experiments/EXP-002-R/stage1-mock-e2e-drill-remediated.json` |
| **Batch G2** | *(HEAD)* | `S1-F06`（G4）+ 台账/交接包/索引 | `STAGE1-OWNER-AUTHORIZATION-REQUEST.md`, `28-*.md`, `29-*.md`, `README.md`, `EXP-002-R-cognitive-control-and-learning.md` |

---

## 3. Astra 6.1 定向工程准入复验清单（`S1-F01..S1-F07`）

| Finding | 定向复验命令 / 目标 | 预期观察结果 |
|---|---|---|
| **`S1-F01`**（`fork=false` 零分支请求） | `go test -race -count=1 -v -run TestBatchA_S1F01 ./internal/cogevo/exp002r/...` | `fork=false` 与 `unmatched_no_precedent` 产生 `0` 臂、`0` 分支请求，不入配对分母 $N$ |
| **`S1-F02`**（OS 内核级沙箱 + 禁网） | `go test -race -count=1 -v -run TestBatchE_S1F02 ./internal/cogevo/exp002r/...` | macOS `sandbox-exec` 默认拒绝 Profile 拦截全部混淆路径读取（Verifier/参考补丁/兄弟臂/宿主金丝雀）、目录列举、Verifier 写工作区、直接回环 TCP（`EPERM`, `0` 连接）、符号/硬链接 |
| **`S1-F03`**（标准 OpenAI 协议严格校验） | `go test -race -count=1 -v -run TestBatchB_OpenAI ./internal/cogevo/exp002r/...` | 标准 `tools` JSON Schema、`choices[0].message`、`assistant.tool_calls`↔`tool_call_id`、响应 `model` 锁定、SSE/畸形工具/纯隐藏推理均 fail-closed |
| **`S1-F04`**（请求前原子预留 + 持久停机） | `go test -race -count=1 -v -run 'TestBatchC_|TestBudgetGates' ./internal/cogevo/exp002r/...` | 并发 `MaxTokens=1000` 严格 `<=1000`（`0` 超支）；`$15.00 USD` 预留硬拦截；缺失/部分/负值/仅总计 usage、超 `2 MiB` 响应、超时、`fsync` 失败与 `Stop()` 均触发重启不清空的持久停机；篡改/孤立 `.tmp`/未决 `in_flight` 拒绝启动 |
| **`S1-F05`**（Verifier 超时与进程树清理） | `go test -race -count=1 -v -run TestBatchD_S1F05 ./internal/cogevo/exp002r/...` | 20/20 题初始/作弊/正确/超时全矩阵通过；超时归 `verifier_timeout`（绝非 `verifier_failed`）；`0` 存活孙进程、`0` 超时后写入 |
| **`S1-F06`**（G4 美元硬上限与协议/账务契约） | 审阅 [`STAGE1-OWNER-AUTHORIZATION-REQUEST.md`](experiments/EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md) | 含 `$15.00 USD` 保守预留硬上限（`$0.56/$0.84` 2× 倍率）、五层分离账务、OpenAI wire 协议/无 fallback/持久停机/原臂恢复绑定 |
| **`S1-F07`**（完整快照绑定 + 0 逻辑漂移） | `go test -race -count=1 -v -run 'TestBatchA_S1F07|TestBatchF_S1F07' ./internal/cogevo/exp002r/...` | 拒符号/硬链接；绑定全执行输入；实测 `FinalGitHead`；跨独立临时目录双次重跑 `0` 逻辑快照哈希与计量漂移 |

---

## 4. Gemini Carbon 定向科学准入复验清单（`EXP002R-ADM-01..04`、`EXP002R-STAT-03` 与 Stage 2 延期）

| Finding | 定向复验命令 / 目标 | 预期观察结果 |
|---|---|---|
| **`EXP002R-ADM-01`** | `TestBatchB_OpenAIChatCompletionsStrictProtocol` | OpenAI 标准多轮工具协议完整对齐，隐藏推理剥离且不入快照，纯隐藏推理 fail-closed |
| **`EXP002R-ADM-02`** | `TestBatchB_ADM02_ADM03_ADM04_InterventionSemantics` | `inject_hint` 统一使用 `read_via=read_precedent`，`diagnostic_class=` 严格取自真实可观察异常类，绝不泄露 `spec.TaskID` |
| **`EXP002R-ADM-03`** | `TestBatchB_ADM02_ADM03_ADM04_InterventionSemantics` | 彻底删除 `\|\| lpErr == lowerExp` 与 `spec.ExpectedErrorClass` 偷看；排除只读检查 `bash` 命令误触发；`S1-15..17` 与 `"sh: syntax error"` 均干净弃权 |
| **`EXP002R-ADM-04`** | `TestBatchB_ADM02_ADM03_ADM04_InterventionSemantics` + `stage1-mock-e2e-drill-remediated.json` | 盲法槽位目录 `slot_0/1/2` + `/workspace` 输出脱敏；同时报告 `HintBytes` 与 `HintApproxTokens` 及 `equalBytesDoesNotImplyEqualTokens=true` |
| **`EXP002R-STAT-03`** | `TestBatchD_STAT03_AgentArmTimeoutCountsAsITTFailureNotInfraDrop` | 单臂超时标记 `agent_arm_timeout`，`VerifierPassed=false, InfraIncomplete=false`，保留在配对统计分母中（ITT 失败，绝不静默丢弃） |
| **Stage 2 延期确认** | [`28-exp002r-stage1-admission-remediation-ledger.md`](28-exp002r-stage1-admission-remediation-ledger.md) + G4 §6 | `EXP002R-STAT-01`（固定顺序层级门控）、`EXP002R-STAT-02`（生态先例校准）、`EXP002R-CORPUS-01`（真实多文件留出仓）均明确登记延期至 Stage 2，不扩建、不误称 Stage 1 有功效显著性 |

---

## 5. 一键全量复现与边界验证命令（零付费、零外网）

```bash
cd /Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/exp002r-stage1-admission-fixes

# 1. 代码格式、静态检查与全量 -race 测试（含 14 项故障矩阵与 20 题 Mock E2E）
gofmt -l internal/cogevo/
go vet ./internal/cogevo/...
go test -race -count=1 ./internal/cogevo/...

# 2. 验证 live 模式硬拒绝 & dry-run 与 Phase 7 冻结工件逐字节一致
go run ./internal/cogevo/cmd/exp002r-runner -mode=live || true
go run ./internal/cogevo/cmd/exp002r-runner -mode=dry-run -fixed-timestamp=2026-12-03T00:00:00Z -out /tmp/dryrun-check.json
diff -u docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase7.json /tmp/dryrun-check.json
rm -f /tmp/dryrun-check.json

# 3. 验证 20 题冻结任务仓 123/123 文件未改 & 零越界变更
(cd docs/cognitive-evolution/experiments/EXP-002-R/stage1-corpus && shasum -a 256 -c MANIFEST.sha256 | wc -l)
git diff --stat ae33f58..HEAD -- ':!internal/cogevo' ':!docs/cognitive-evolution'
```
