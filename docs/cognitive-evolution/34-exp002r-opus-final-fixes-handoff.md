# 34 — EXP-002-R Opus 最终审查修复：独立复验交接包（Sol 工程复验 & Carbon 科学协议定向复验）

**归档索引（当前状态）**：[35 — Gate A 最终验收](35-exp002r-gate-a-final-acceptance.md)已取代本历史交接的待复验状态；[33 §7 — 最终台账](33-exp002r-opus-final-findings-disposition-ledger.md#7-最终-finding-registerowner-验收)与 [36 — Gate B 外部前置](36-exp002r-provider-admission-prerequisites.md)分别记录关闭项与尚缺的在线门禁。以下保留 `22feeeed` 的交接原貌。

> [!IMPORTANT]
> **候选状态：`FIXED_PENDING_INDEPENDENT_REVERIFY`。实验状态不变：`EXP-002-R = NOT_READY`，`AllowPaidNetwork = false`，`NewAdmissionProxy` 对真实上游返回 `ErrUntrustedUpstream`，runner 无 live 模式。**
> - 修复方（全部为 `claude-opus-5-5:high`）不关闭任何 Finding，也不给出独立 PASS；
> - 本轮 0 次真实 Provider 请求，未读取任何 Key；
> - 改动只在 `internal/cogevo/` 与 `docs/cognitive-evolution/`；未改历史审核工作树、冻结任务仓、历史工件、共享生产 Core 或正式 TB2；未推送、未合并、未发布。

## 1. 复验对象

- **分支**：`fix/exp002r-opus-final-findings`，工作树 `wt/exp002r-opus-final-fixes`
- **代码候选**：`1dabb8b8a1178304f39fefe3b0437065ed4679ac`（Tree `c0a5650072998cca15340e6bb3d586f393f1d9f1`）。其后只有文档/证据提交，不改代码；复验报告请绑定所审核的确切 SHA。
- **基线**：`dc4d48eefc91e2ac7a474e41fccab609b64da063`（Opus 审查对象）；`288d0d51` = 原样导入的 Opus 42 个探针（10 RED + 32 Holds）
- **处置台账**：[33](33-exp002r-opus-final-findings-disposition-ledger.md)（逐项提交、测试名、原始输出路径）

提交链（`git log --first-parent dc4d48ee..1dabb8b8`）：

| 提交 | 内容 | 切片报告 |
|---|---|---|
| `288d0d51` | 导入 Opus 探针作为回归基线 | — |
| `d5f796eb` ← `75292ccb` | 宿主 Git 控制平面隔离（SNAPSHOT-01/02） | [GITTRUST](experiments/EXP-002-R/opus-final-fixes/slices/GITTRUST.md) |
| `c7845e71` ← `c129549c` | 单进程拒绝不参与 $t^*$；工具描述（SANDBOX-01/02） | [SANDBOX](experiments/EXP-002-R/opus-final-fixes/slices/SANDBOX.md) |
| `b3fd9d02` ← `7f6af2f4` | 思考关闭 + 默认锁定的 Provider 预检（SANDBOX-03/04、PREFLIGHT-01） | [PROVIDER](experiments/EXP-002-R/opus-final-fixes/slices/PROVIDER.md) |
| `cda24afc` ← `04e2c232`、`c42ae474` | 预算实验身份锚点、超报估价、停机退出（BUDGET-01/03） | [BUDGET](experiments/EXP-002-R/opus-final-fixes/slices/BUDGET.md) |
| `0affb599` | 删除合并后重复的 `sha256Hex` | — |
| `345beab7` | 合并工具描述后重钉预检请求哈希 | PROVIDER |
| `4b362f9b` ← `a98f2c47` | 臂局部 ITT 超时、结构化停止原因、运行状态对账（LIFECYCLE-01/02/04、SNAPSHOT-03） | [LIFECYCLE](experiments/EXP-002-R/opus-final-fixes/slices/LIFECYCLE.md) |
| `ffae57df` ← `13990443` | Verifier 超时矩阵同步到可信启动事件（Astra MATRIX-01、LIFECYCLE-06） | [MATRIX](experiments/EXP-002-R/opus-final-fixes/slices/MATRIX.md) |
| `7d280dfb` | 跨臂隔离与隐藏推理改为实测（LIFECYCLE-03） | LIFECYCLE §2 |
| `1dabb8b8` | hooks 金丝雀不再依赖索引时序 | GITTRUST §10 |

## 2. 复验范围

### 2.1 门禁 1a：独立工程复验（建议 GPT-6.2 Sol，未参与实现）

19 项 Opus Finding + Astra 矩阵，逐项对照 [33 §2–§4](33-exp002r-opus-final-findings-disposition-ledger.md)。修复方认为最值得独立检查的点：

1. **LIFECYCLE-01 错误契约**：停机运行时 `RunStage1PairedFork` 返回 `err == nil`，状态只在 `runStatus` 与 `CompletionErr()` 中表达（为保留 Opus 预算 Holds 探针的 `t.Fatal(err)` 形状）。请确认所有调用方（runner、20 题演练测试）都检查了 `CompletionErr()`。
2. **被反转的 Opus Holds 探针**：`TestOpusFinalLifecycle_Holds_ArmDeadlineHaltEndsWholePilotWithNilError` 的断言被反转（原断言固定缺陷行为）。差异：`experiments/EXP-002-R/opus-final-fixes/raw/opus-probe-diff-288d0d51-to-head.patch`。
3. **SANDBOX-01 分类器**：`single_process.go` 按命令形状预测拒绝，作业启动证据决定最终处置；`true; exit 128` 被保守判为拒绝。外部程序内部被内核拒绝的操作仍记为 `domain_failure`（已公开限制）。
4. **SNAPSHOT-01 信任边界**：唯一的 git `exec` 在 `gittrust.go`；临时 `GIT_DIR` 的复制白名单与 fail-closed 列表；Seatbelt 对 `<workspace>/.git` 的拒写规则必须位于工作区允许规则之后（最后匹配生效）。`.git` 备份仍未做哈希绑定（已知限制）。
5. **BUDGET-01 信任模型**：注册表是 Owner 自持的普通文件，防崩溃、重跑、清理与误操作，不防有完整写权限且有意改写全部记录的主体。
6. **LIFECYCLE-03 检测边界**：金丝雀只能发现**写入**兄弟槽位的内容；只读兄弟槽位不在其检测范围内（由 Seatbelt 与文件工具路径检查约束）。
7. **MATRIX 测试钩子**：`testHookSandboxLaunch` 在生产中为 nil，只由 `_test.go` 赋值；请确认三个调用点不改变非测试路径。
8. **SYS-01 未实现**：仅登记为本地前置（门禁 3b），请确认文档没有把它写成已解决。

### 2.2 门禁 2a：Gemini Carbon 受影响科学协议定向复验

只看本轮改变的科学口径（协议 [EXP-002-R](experiments/EXP-002-R-cognitive-control-and-learning.md) §1.2 第 5 项与 §1.3；[G4](experiments/EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md) §5、§7）：

- $t^*$ 只认可信结构化 `domain_failure`；单进程策略拒绝、启动失败、超时、截断等不触发分叉、不参与先例匹配；三臂同一规则；
- 模型可见工具描述变化及 `ToolSchemasSHA256` 变化（v4 → v5 完整/逻辑快照哈希随之变化，见 §3）；
- Stage 1 思考关闭（Owner D-1），结果不与 TB2 思考模式结果直接比较；
- `branch_token_budget_exhausted` 运行 Verifier 并计入 ITT；`run_budget_exhausted` 为第 13 类结局（基础设施不完整）；
- 臂截止不取消在途请求，单臂超出 900s 的上界为一个单请求超时（120s）；
- 运行级停止后 `halted_incomplete`、`tasksNotAttempted` / `armsNotRun` 显式登记，不完整运行不得作为 Stage 1 试点结果；
- `hiddenReasoningResponses` 必须为 0；`crossArmIsolationClean` 改为实测。

## 3. 20 题 Mock E2E v5 双次独立重放

参考夹具驱动的工程演练（`referenceFixtureDriven=true`），**不证明任何真实模型认知收益**。

| 项 | v4（`final-local-closure/`） | v5-a | v5-b |
|---|---|---|---|
| SHA-256 | — | `be0495fe648f0c75d5e48c231cef2240fa9a8ff490ee8d5cc0cecf90b06cfa6c` | `58b627117de38acf3887f106ffddb5d2f0b32a5b8e5cd27f81c8d3dbcd9b4567` |
| schema | `exp002r-stage1-local-closure-v4` | `…-v5` | `…-v5` |
| 尝试 / 可分叉 / 无先例 / 预分叉基础设施错误 | 20 / 17 / 3 / 0 | 20 / 17 / 3 / 0 | 20 / 17 / 3 / 0 |
| 代理请求 / 总 Token | 246 / 293,869 | 246 / 293,869 | 246 / 293,869 |
| 结局计数 | — | `verifier_passed` 45，`verifier_failed` 6 | 同 v5-a |
| `runStatus` / 停机 / 未确认请求 | — | `completed` / false / 0 | 同 v5-a |
| `hiddenReasoningResponses` / `allCrossArmIsolated` | — | 0 / true | 0 / true |
| `modelConfig.thinking` | （`thinkingEffort: medium`） | `disabled` | `disabled` |

- v5-a 与 v5-b 逐字段比较：只有各臂 `effectiveTimeMs` 不同（`nonDeterministicFieldsAllowlist` 内）。
- `compare_replays.py` 检查通过（`candidateChecks: []`）：两次重放身份与协议字段完全一致；v4 → v5 配对结局与分叉状态 0 变化。
- v4 → v5 只有 17 个分叉任务的 `preForkFullSnapshotHash` 与 `canonicalLogicalSnapshotHash` 变化：完整快照哈希覆盖 `ToolSchemasSHA256` 与 `ModelConfig`（`snapshot.go` `computeSnapshotHashes`），二者本轮按设计改变；工作区哈希、对话前缀哈希与环境指纹 20 题全部不变。
- 文件：`experiments/EXP-002-R/opus-final-fixes/mock-e2e-v5/{stage1-mock-e2e-v5-a.json, stage1-mock-e2e-v5-b.json, v4-vs-v5-diff.json, run.txt}`（`run.txt` 为两次运行的控制台输出）。

## 4. 复现命令（在工作树根目录执行）

```bash
# 1. 改动边界与历史工件
git diff --stat dc4d48ee..HEAD -- ':!internal/cogevo' ':!docs/cognitive-evolution'   # 期望无输出
(cd docs/cognitive-evolution/experiments/EXP-002-R/stage1-corpus && shasum -a 256 -c MANIFEST.sha256)   # 123 OK
git diff --stat dc4d48ee -- docs/reviews \
  docs/cognitive-evolution/experiments/EXP-002-R/{stage1-corpus,astra-remediation,final-local-closure} \
  docs/cognitive-evolution/experiments/EXP-002-R/stage1-mock-e2e-drill.json \
  docs/cognitive-evolution/experiments/EXP-002-R/stage1-mock-e2e-drill-remediated.json \
  docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run{,-phase6,-phase7}.json   # 期望无输出

# 2. 静态检查与全量 -race（本机约 6.5 分钟）
gofmt -l internal/cogevo/
go vet ./internal/cogevo/...
go test -race -count=1 -timeout=900s ./internal/cogevo/...

# 3. Opus 42 个探针（10 RED 应为 9 PASS + 1 SKIP；32 Holds 全 PASS）
go test -race -count=1 -v -run 'TestOpusFinal' ./internal/cogevo/exp002r/ 2>&1 | grep -E '^--- '

# 4. 本轮新增/改动的定向测试
go test -race -count=1 -run 'TestGitTrust_|TestSingleProcess|TestBuildOpenAIChatRequest|TestPreflight|TestBudgetIdentity_|TestBudgetReport_|TestLifecycleITT_|TestLifecycleCanary_|TestBatchD_|TestRV01_|TestRV02_|TestProtocolSync_' ./internal/cogevo/exp002r/
go test -race -count=1 ./internal/cogevo/cmd/exp002r-runner/ ./internal/cogevo/cmd/exp002r-preflight/

# 5. v5 双次重放与 v4 差分
T=$(mktemp -d); go build -o $T/exp002r-runner ./internal/cogevo/cmd/exp002r-runner
for r in a b; do $T/exp002r-runner -mode=mock-e2e -fixed-timestamp=2026-12-03T00:00:00Z -out $T/v5-$r.json; done
E=docs/cognitive-evolution/experiments/EXP-002-R
python3.11 -I -B $E/astra-remediation/compare_replays.py $E/final-local-closure/stage1-mock-e2e-v4-a.json $T/v5-a.json $T/v5-b.json

# 6. live 仍被拒绝
go run ./internal/cogevo/cmd/exp002r-runner -mode=live   # 期望非零退出
```

## 5. 已知限制（不在本轮修复范围）

1. `OPUS-FINAL-SYS-01`：Stage 1 live 路径未实现（门禁 3b）。
2. `OPUS-FINAL-LIFECYCLE-05`：`placebo_hint` 信封含 `placebo` 字样，延期至 Stage 2。
3. `.git` 备份未做哈希绑定；外部程序内部被内核拒绝的操作仍记为 `domain_failure`。
4. 单题请求上限拒绝（`TASK_REQUEST_CAP_REACHED`）按运行级预算停止处理。
5. MATRIX 首批负载运行中有 2 次失败（1 次原因未知、未复现；1 次是本轮未改动的既有测试在负载均值约 299 时的 2s 清理时限），原始记录保留在 `raw/matrix/load-runs.txt`。
6. 预算注册表不防有意改写全部记录的本地主体；供应商账单仍是唯一权威支出记录。

## 6. 门禁顺序（G4 §7）

1a（本包 §2.1）→ 2a（本包 §2.2）→ 3a Owner 批准并执行在线验证预检（授权记录绑定 1a 复验过的预检程序提交 SHA）→ 3b `OPUS-FINAL-SYS-01` 实现与独立审核 → 第 4 项 Owner 书面批准 Stage 1。
