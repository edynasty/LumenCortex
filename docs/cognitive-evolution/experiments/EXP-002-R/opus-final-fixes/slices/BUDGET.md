# BUDGET 切片：实验身份锚点、超报估价与停机退出（`OPUS-FINAL-BUDGET-01`、`-02`、`-03`）

切片代理 `BudgetLedgerFix` 提交了代码，但没有发布报告（会话在发布前停止）。本报告由集成方 Opus 根据提交内容、测试输出和 runner 运行记录整理，不是切片代理自述。

## 1. 提交

- `04e2c232`（切片代理）：实验身份注册表、显式 create/resume、runner 标志与报告字段赋值。
- `c42ae474`（集成方补丁）：`04e2c232` 在 `executor.go` 中给 `ProxyObservedOverrunCostUSD`、`ProxyUnconfirmedRequests`、`ProxyLedgerScope` 赋值，但未声明这三个字段，单独无法编译；补丁只加字段声明。
- 合并进集成分支：`cda24afc` 删除与 provider 切片重复的 `sha256Hex`。
- 变更：`experiment_registry.go` +347（新）、`budget_experiment_identity_test.go` +324（新）、`runner_budget_ledger_test.go` +136（新）、`meter_ledger.go` +42、`proxy.go` +18、`executor.go` +27、`cmd/exp002r-runner/main.go` +131。

## 2. 设计

- **不可变身份锚点（BUDGET-01）**：账本之外新增两阶段记录。创建记录 `exp002r-experiment-creation-v1` 绑定 RunID、Stage、计量版本、上游 ID、账本路径、预算配置 SHA-256、授权引用 SHA-256，用 `O_EXCL` + `fsync` 写入；首个账本镜像持久化后再写完成记录 `exp002r-experiment-creation-complete-v1`（绑定创建记录哈希与首个账本校验和）。授权引用写入 `registry/authorizations/<sha>.claim`，只能被一个实验占用。
- **打开模式**：
  - `OpenHermetic`（零值）：只给调用方自持的测试夹具用，记录与账本放在一起；不能发现同一 RunID 换了账本路径。
  - `OpenCreate`：RunID 曾被记录、账本路径已占用、授权引用已被占用时拒绝。
  - `OpenResume`：只恢复已完整创建、未停机、RunID/账本路径/预算配置完全一致的实验；从不创建。
- **runner**：`-state-root <绝对路径> -run-id <ID> -experiment create|resume`。不带 `-state-root` 时是临时目录演练，报告字段 `proxyLedgerScope` 写明 `EPHEMERAL_MOCK_DRILL`（预算与停机不跨调用持久）；带 `-state-root` 时写 `PERSISTENT_OPERATOR_STATE_ROOT`。
- **报告与退出（BUDGET-03）**：`ProxyObservedOverrunCostUSD`（按本地最坏费率对超报 Token 估价，非账单）、`ProxyUnconfirmedRequests`（已放行但用量未确认）。代理停机时 runner 先写报告再非零退出。
- **BUDGET-02**：只改 G4 文案（带合法范围内 usage 的 429/5xx 按 usage 结算、记 `upstream_error`、不停机），代码行为不变，由既有 `Holds_ErrorAndInvalidUsageMatrix` 覆盖。
- **信任模型**：记录是 Owner 自持的普通文件。防崩溃、重跑、临时目录清理、新运行目录、操作失误和部分持久化；不防有完整写权限并有意重写全部记录的主体。供应商账单仍是唯一权威支出记录。

## 3. RED → GREEN

| 探针 | 修复前（`raw/budget/red-before.txt`） | 修复后（`raw/budget/budget-after.txt`） |
|---|---|---|
| `TestOpusFinalBudget_Red_DeletedLedgerSilentlyResetsBudget` | FAIL：删除账本后同一 RunID 重新初始化新预算，`haltedAfterReopen=false`，第 2 次拨号被放行 | PASS |

## 4. 新增测试

- `TestBudgetIdentity_ResumeKeepsCumulativeBudget`：resume 后累计预算延续。
- `TestBudgetIdentity_FailClosedMatrix`：25 个情形全部 fail-closed，包括账本删除/截断/校验和错误、两阶段创建之间崩溃、完成记录丢失、注册表锚点或账本侧锚点删除、创建记录被改、RunID 不一致、Stage/计量版本变化、预算调低/调高、超报停机后 resume、Owner 停止后 resume、重复 create、删掉账本和运行目录后再 create、resume 未知 RunID、同一 RunID 换新运行目录、授权引用复用、resume 时授权不一致、注册表不可读、用 hermetic 打开注册表实验、隐式 RunID 或相对注册表路径、hermetic 创建未完成。
- `TestBudgetReport_OverrunLocalTariffCostAndUnconfirmedCount`：两次并发超报的估价与 RV-02 账本一致；超时记为未确认，不按零入账。
- `TestRunnerBudget_HaltedExperimentRestartRefusedBeforeDial`、`TestRunnerBudget_LedgerFlagsRequireExplicitIntent`、`TestRunnerBudget_HaltedExperimentExitsNonZero`。

## 5. runner 运行记录（`raw/budget/runner-*.txt`）

- 临时演练：exit 0，报告 136530 字节。
- `-state-root` 持久 create：exit 0。
- 同一 RunID 再次 create：exit 1，`experiment already exists or was partially created; create refused`。

## 6. Holds

切片内全部 `TestOpusFinalBudget_Holds_*` 通过（`raw/budget/budget-after.txt`）。切片 `-race` 全量（`raw/budget/final-race.txt`）中只有其他切片的 Red 探针失败，与基线一致。

## 7. 残余限制

- 注册表与账本是本地普通文件，不是供应商侧硬上限（Owner D-3）。
- `ProxyObservedOverrunCostUSD` 是本地费率估价，不是账单。
