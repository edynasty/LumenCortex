# EXP-002-R — Final Local Admission Closure 双独立定向复验交接包（Astra & Carbon）

> [!IMPORTANT]
> **当前候选状态：`CANDIDATE_FIXED_PENDING_ASTRA_CARBON`（仅本地准入收尾）**
> **实验准入状态：`EXP-002-R = NOT_READY` ｜ `AllowPaidNetwork = false` ｜ `NewAdmissionProxy` 真实上游硬返回 `ErrUntrustedUpstream`**
> - 本交接包**不自闭任何 Finding**，**不构成**真实 Provider 在线运行或 Stage 1 授权；
> - 全部改动严格限定在独立分支 `fix/exp002r-final-local-closure`（工作树 `wt/exp002r-final-local-closure`）的 `internal/cogevo/` 与 `docs/cognitive-evolution/` 内；
> - 未改动 `fix/exp002r-stage1-astra-findings`（`d6ec6de5`）、未改动任何历史审核工作树、未改动 `stage1-corpus/` 或任何历史冻结工件、未改动共享生产 Core 或正式 TB2、未推送/合并/发布；
> - 维持：`ID-10 = PRODUCTION_BLOCKER_OPEN`、`COG-EXPERIENCE-STEP-DEADLOCK = OPEN`、生产集成 = `BLOCKED`、Stage 1 禁用恢复（`HTTP 403 RECOVERY_DISABLED`）。

---

## 1. 精确提交链与不可变锚点

> 注：最终文档冻结提交的 Commit/Tree SHA 由最终交付报告给出（Git 对象正文中不可引用自身 SHA）。以下为精确代码与 v4 演练工件锚点：

| 阶段 / 内容 | Commit SHA | Tree SHA |
|---|---|---|
| **冻结输入基线（Astra `d6ec6de5`，只读未改）** | `d6ec6de509a65196fb64242b803097826068900f` | `e0c6aa03f3da97ee90d469d9c7c9fa4ccc56cc1f` |
| **Step 1：`RV-01` 快照恢复前零副作用契约 + `ToolSchemasSHA256` 绑定 + 8 用例 RED→GREEN** | `7a1762c581dde9526acf98d7868a99e3ae0b90bb` | `cfe58c48dbd50fb0e99f878ad2be8934522e68cd` |
| **Step 2：`RV-02` `PairedForkRunReport` 停机/未确定锁定/超报账务透传 + RED→GREEN** | `e9a53c5d509b78eeef9fc5f5f9914a7f4db27a3b` | `f0055b9c4b5cdbc5985131c7b5766fdce11179af` |
| **Step 3：`EXP002R-REG-OBS-01` `bash` 单进程说明、`EXP002R-REG-DOC-01` 注释与 `batch_d` 确定性启动屏障** | `1f04ee6937b5498a47eb5d6aef33e2e68345888d` | `f8e6fc402a09e43b573de14b01aa674c110c1bcb` |
| **Step 4：v4 20 题 Mock E2E 双次独立重放（`v4-a`, `v4-b`）与 `v3-vs-v4-diff.json`** | `97226f4a22d029501d470b4031851f72b9bf70a7` | `a740d5756d013fce7e28c8e2f9df3ea4a4049e0d` |

---

## 2. 本轮精确范围与未改边界（定向复验无需重审已通过区域）

### 2.1 本轮变动文件（相对 `d6ec6de5`）
- **代码与测试（全部在 `internal/cogevo/exp002r/`）**：
  - `snapshot.go`（`RV-01`：`ToolSchemasSHA256` + `validateSnapshotForRestore` 零副作用前置校验）
  - `executor.go`（`RV-02`：报告 6 个停机/账务字段 + `v4` schema；`EXP002R-REG-DOC-01` $t^*$ 注释同步）
  - `protocol_openai.go`（`EXP002R-REG-OBS-01`：`bash` 工具描述显式说明 Stage 1 单进程限制）
  - `batch_d_verifier_itt_test.go`（负载自适应超时矩阵阈值 + `TestBatchD_S1F05_DeterministicStartupBarrierTimeout`）
  - `executor_and_gates_test.go`（仅 `gofmt` 格式清理，0 逻辑变更）
  - 新增测试：`rv01_closure_test.go`、`rv02_closure_test.go`、`protocol_sync_test.go`
- **证据与文档（全部在 `docs/cognitive-evolution/`）**：
  - 新增证据：`experiments/EXP-002-R/final-local-closure/{rv01-red.txt,rv01-green.txt,rv02-red.txt,rv02-green.txt,stage1-mock-e2e-v4-a.json,stage1-mock-e2e-v4-b.json,v3-vs-v4-diff.json}`
  - 新增文档：`31-exp002r-final-local-closure-ledger.md`、`32-exp002r-final-local-closure-handoff.md`、`experiments/EXP-002-R/PROVIDER-ONLINE-VALIDATION-REQUEST.md`
  - 同步更新：`experiments/EXP-002-R-cognitive-control-and-learning.md`、`experiments/EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md`、`README.md`

### 2.2 保持原样未改的既有通过边界
- `proxy.go` 核心预留/停机/恢复禁用/`ErrUntrustedUpstream` 逻辑、`procgroup.go`、`sandbox.go`、`corpus.go`、`verdict.go`、`tools.go`、`stats.go`、`mock_provider.go`、`cmd/exp002r-runner/main.go` 均 **0 行修改**；
- `stage1-corpus/`（123 文件）、`astra-remediation/`（v3-a/b 与全部 57 项历史审核索引）、`stage1-mock-e2e-drill*.json`、`offline-dry-run*.json`、`EXP-010/011/012` 均 **0 字节修改**。

---

## 3. v4 20 题 Mock E2E 双次重放与 v3 差分摘要

| 核验维度 | `v3-a`（`d6ec6de5`） | `v4-a`（`97226f4a`） | `v4-b`（`97226f4a`） | 判定 |
|---|---:|---:|---:|---|
| 任务 / 合格分叉 / 未匹配弃权 / 预分叉基础设施错 | `20 / 17 / 3 / 0` | `20 / 17 / 3 / 0` | `20 / 17 / 3 / 0` | 完全一致 |
| 臂数 / 有效通过 / 有效失败 / 基础设施不完整 | `51 / 45 / 6 / 0` | `51 / 45 / 6 / 0` | `51 / 45 / 6 / 0` | 完全一致 |
| 请求数 / 输入（含缓存）/ 输出 / Total Tokens | `246 / 278,125 (247,865) / 15,744 / 293,869` | `246 / 278,125 (247,865) / 15,744 / 293,869` | `246 / 278,125 (247,865) / 15,744 / 293,869` | 完全一致 |
| `preForkWorkspaceHash` / `preForkConvPrefixHash` 较 v3 变化 | 基线 | `0/17` / `0/17` | `0/17` / `0/17` | 工作区与对话前缀零漂移 |
| `preForkFullSnapshotHash` / `canonicalLogicalSnapshotHash` 较 v3 变化 | 基线 | `17/17` / `17/17` | `17/17` / `17/17` | 预期更新（绑定 `ToolSchemasSHA256` + 更新 `bash` 单进程说明 + `exp002r.logical.v3\x00` 域标签）；`v4-a == v4-b` 100% 一致 |
| RV-02 新增字段 | 无 | `proxyHalted=false`, `proxyUncertainLockedTokens=0`, `proxyObservedOverrunTokens=0`, `proxySettledEstCostUsd=0.16897496` | 完全一致 | 正常完结与异常停机均准确透传 |
| 真实费用与授权锁 | `UNKNOWN`, `NOT_READY`, `AllowPaidNetwork=false` | `UNKNOWN`, `NOT_READY`, `AllowPaidNetwork=false`, `supplierBillCapVerified=false` | 完全一致 | 硬门禁完好 |

> 再次声明：`referenceFixtureDriven = true`，本演练**仅验证本地工程链路与确定性重放，绝不代表真实模型认知收益**。

---

## 4. 两位独立审阅员最小定向复验清单

### 4.1 Astra 最终定向复验重点（工程 / 安全 / 账务）
1. **`RV-01`（`snapshot.go` + `rv01_closure_test.go`）**：核验 `RestoreForkSnapshotToArm` 是否在任何目录创建、`.git` 复制或文件写入之前拦截：(a) 空/全零/错配环境指纹；(b) 半截工具调用轮、缺失 tool result、重复 `tool_call_id`；(c) 篡改文件内容、全快照哈希、逻辑哈希或 `ToolSchemasSHA256`，且失败后目标目录不存在（零副作用）。
2. **`RV-02`（`executor.go` + `rv02_closure_test.go`）**：核验在 `MaxTokens=1000` / 两次 `237` 预留 / 两次 `600` 超报持久停机场景下，`PairedForkRunReport` 是否完整暴露 `ProxyHalted=true`、`ProxyHaltReason`、`ProxyTotalTokens=0`、`ProxyUncertainLockedTokens=474`、`ProxyUncertainLockedCostUSD>0`、`ProxyObservedOverrunTokens=1200`（不混入结算、不双计锁定）、`ActualCostStatus=UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`、`SupplierBillCapVerified=false`。
3. **`batch_d` 启动屏障与 v4 双次重放**：核验 `TestBatchD_S1F05_DeterministicStartupBarrierTimeout` 与 `v3-vs-v4-diff.json`，确认未改动任何历史工件或 `stage1-corpus/`，且 `NewAdmissionProxy` 仍硬返回 `ErrUntrustedUpstream`、`-mode=live` 仍硬拒绝。

### 4.2 Gemini Carbon 最终定向复验重点（科学协议 / 诚实边界 / 在线验证前提）
1. **`EXP002R-REG-DOC-01`**：核验 `EXP-002-R-cognitive-control-and-learning.md` §1.2、`STAGE1-OWNER-AUTHORIZATION-REQUEST.md` §3 与 `executor.go` 的 $t^*$ 定义均已统一为“包含首次合格领域执行失败的完整公开工具调用轮结束时刻”。
2. **`EXP002R-REG-OBS-01` & `EXP002R-LIMIT-SINGLEPROC`**：核验 `protocol_openai.go` 的 `bash` 工具描述对三臂完全一致地告知 Stage 1 单进程限制且纳入 `ToolSchemasSHA256`，并在主协议与 G4 中正式登记为 Stage 1 工程限制（不外推为通用多进程沙箱）。
3. **G4 与独立 Provider 在线验证申请**：核验 `STAGE1-OWNER-AUTHORIZATION-REQUEST.md` 诚实声明 `$15.00 USD` 仅为本地预留阈值而非供应商账单硬上限、Stage 1 禁用恢复，且 `PROVIDER-ONLINE-VALIDATION-REQUEST.md` 清晰拆分 6 大核验维度并明确“2 次成功调用不能自动证明未来所有请求的最坏 Token 上界”。

---

## 5. 一键复现验证命令（零付费、零外网、零 Key）

```bash
# 1. 核验提交差异边界（相对 ae33f58 零外部越界）
git diff --stat ae33f58..HEAD -- ':!internal/cogevo' ':!docs/cognitive-evolution'

# 2. 核验 20 题冻结任务仓（123/123）与历史工件未改
(cd docs/cognitive-evolution/experiments/EXP-002-R/stage1-corpus && shasum -a 256 -c MANIFEST.sha256)
git diff d6ec6de5..HEAD -- \
  docs/cognitive-evolution/experiments/EXP-002-R/stage1-corpus \
  docs/cognitive-evolution/experiments/EXP-002-R/astra-remediation \
  docs/cognitive-evolution/experiments/EXP-002-R/stage1-mock-e2e-drill.json \
  docs/cognitive-evolution/experiments/EXP-002-R/stage1-mock-e2e-drill-remediated.json \
  docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run.json \
  docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase6.json \
  docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase7.json

# 3. 静态检查与全量 -race 测试
gofmt -l internal/cogevo/
go vet ./internal/cogevo/...
go test -race -count=1 -timeout=420s ./internal/cogevo/...

# 4. 定向验证 RV-01 / RV-02 / 协议同步 / 启动屏障
go test -race -count=1 -v -run 'TestRV01_|TestRV02_|TestProtocolSync_|TestBatchD_S1F05_DeterministicStartupBarrierTimeout' ./internal/cogevo/exp002r/...

# 5. 验证 v4 双次独立重放与 v3 差分
python3.11 -I -B docs/cognitive-evolution/experiments/EXP-002-R/astra-remediation/compare_replays.py \
  docs/cognitive-evolution/experiments/EXP-002-R/astra-remediation/stage1-mock-e2e-v3-a.json \
  docs/cognitive-evolution/experiments/EXP-002-R/final-local-closure/stage1-mock-e2e-v4-a.json \
  docs/cognitive-evolution/experiments/EXP-002-R/final-local-closure/stage1-mock-e2e-v4-b.json

# 6. 验证 -mode=live 仍硬拒绝
go run ./internal/cogevo/cmd/exp002r-runner -mode=live
```

---

## 6. 仍未关闭的外部准入前置（非本地代码可单方面解除）

本地准入收尾完成后，真实付费运行仍受以下三项外部前置硬阻断，在逐项满足前**绝不解除 `ErrUntrustedUpstream` 或 `AllowPaidNetwork = false`**：
1. Astra & Carbon 对本交接候选独立签发最终定向复验 PASS；
2. Owner 书面批准并完成独立 [`PROVIDER-ONLINE-VALIDATION-REQUEST.md`](experiments/EXP-002-R/PROVIDER-ONLINE-VALIDATION-REQUEST.md)（最多 2 次非敏感短请求，核验协议、真实路由溯源、Usage/真实账单与可信最坏 Token 上界依据）；
3. Owner 书面批准 [`STAGE1-OWNER-AUTHORIZATION-REQUEST.md`](experiments/EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md) 解锁 Stage 1（20 题工程试点）。

### 6.1 Opus 最终系统审查补注（2026-12-04，`OPUS-FINAL-SYS-01`）

上述三项只是**外部**前置，并不完整。Opus 最终系统审查（`review/exp002r-opus-final-acceptance-dc4d48ee` @ `ae94b2b9`）核实：当前代码**没有任何真实上游运行路径**——`NewAdmissionProxy` 无条件拒绝（`proxy.go`）、计量契约只有 `loopback-fixture-v1` 与 `research-mock-v1`、代理只支持明文 HTTP 且不带认证头、`exp002r-runner` 没有 live 模式。因此还存在一项**本地**前置：

0. **Stage 1 live 路径实现 + 独立审核（本地前置，先于第 3 项）**：真实计量契约版本（把在线验证申请的“依据 A/B”写成代码）、带认证的 TLS 上游传输、执行器 live 模式与 Key 处理（只读引用既有授权 Key，不打印、不落盘），以及跨重启持久账本（`OPUS-FINAL-BUDGET-01`，已在 `fix/exp002r-opus-final-findings` 修复，待复验）。这些代码直接经手凭据和真实费用，必须作为独立差异提交并经过独立审核；G4 签字绑定到该经审核的 live 路径提交 SHA。

另按 Owner D-3（2026-12-04）：本地请求/Token 护栏 + 事后账单对账**不被接受**为真实运行的可信成本上界。live 路径的审核必须同时给出可信成本上界依据（供应商侧硬限，或经验证的最坏 Token 上界），否则 `ErrUntrustedUpstream` 不得解除。本补注之后的统一处置台账见 [33](33-exp002r-opus-final-findings-disposition-ledger.md)。
