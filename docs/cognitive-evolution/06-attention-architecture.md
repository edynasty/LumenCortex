# 06 — L3：注意力控制、病因分层与特异度阈值门控（Attention Architecture & NEVI Estimand）

- **状态**：`PHASE5_CONVERGED_CANDIDATE`（`DF-4` 实施范围；**L3 门控算法与参数不冻结**；所有在线因果任务效用严格保持 **`UNPROVEN_OFFLINE_REQUIRES_EXP002R`**）
- **原型代码**：[`internal/cogevo/eca/l3_metacog.go`](../../internal/cogevo/eca/l3_metacog.go)、[`internal/cogevo/attention/attention.go`](../../internal/cogevo/attention/attention.go)
- **对应实验**：`EXP-008`、`EXP-010`（Phase 4 冻结快照）、[`EXP-011`](experiments/EXP-011-phase5-convergence-validation.md) Part 3；在线配对分叉协议见 [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md)（`NOT_READY`）

---

## 1. 理论基础与 Phase 5 关键收敛（`DF-4`）

1. **NEVI 是规范性理论估计量（Estimand），不是已校准离线算法（`OPUS-ECA-09`）**：
   $$\mathrm{NEVI}(h \mid s_t, c_t) = \mathbb{E}\big[U(\tau \mid \text{do}(a_{\text{hint}}(h)), s_t) - U(\tau \mid \text{do}(a_{\text{silent}}), s_t)\big] - C_{\text{token}}(h, s_t) - C_{\text{distract}}(h, s_t) - C_{\text{wrong\_transfer}}(h, s_t)$$
   在任何离线静态日志上，$\Delta U_{\text{causal}}$ 与 $C_{\text{distract}}$ 均**不可识别**。Phase 4 曾把两档 IDF 阈值启发式命名为 `nevi_proxy_gate`，Opus `OPUS-ECA-09` 指出其数学上等价于简单的两档 IDF 阈值门（首次 $>14.4$ nats、重复 $>8.31$ nats）却借用了决策论名义。Phase 5 按 `DF-4` **正式更名为 `specificity_threshold_gate`**（保留 `ArmNEVIProxyGate` 废弃别名兼容编译，`ProxyCalibrated` 恒为 `false`）。
2. **`ErrorEtiology` 降级为描述与分层变量，严禁作为硬抑制门（`DF-4` / `OPUS-ECA-24`）**：
   - Opus `OPUS-ECA-24` 与 Phase 5 消融证实：若把 `contract_self_diagnosing` 或 `env_discovery_probe` 作为硬抑制门，会一刀切丢弃 `first_fail_push` 中 `121` 次、`repeat_fail_push` 中 `85` 次、`specificity_threshold_gate` 中 `106` 次推送——其中包含部分真实的跨会话可复用排障线索（例如反复发生的工具契约或环境依赖陷阱）。
   - 因此，Phase 5 保留 `ClassifyEtiology`（并吸收 Opus `OPUS-ECA-07` 修复：限制 `old_string`/`citation`/`note text` 等契约正则仅作用于 `editTools`/`contractTools`，不再把 `bash` 物理输出中的 `"excitation"` 误判为工具契约错），但将其定位严格收敛为**遥测与 `EXP-002-R` 分层分析变量**，绝不硬抑制候选推送。
3. **无推送强对照必须同台竞争（Owner 冻结原则 #10 & `DF-8`）**：所有新认知干预默认属于软辅助；`error_pull_prompt`（零动态推送静态提示）与 `silent_control`、`placebo_hint` 在 `EXP-002-R` 配对分叉实验中同台竞争——若主动推送未证明正向净因果收益，则正式放弃主动推送。

---

## 2. 六臂控制矩阵与核心算法（`DF-4`）

实现于 [`internal/cogevo/eca/l3_metacog.go`](../../internal/cogevo/eca/l3_metacog.go)（`L3SessionTracker.ObserveCall` + `Decide`）：

| 臂 ID（规范名） | 触发逻辑 | 通道形式 | 病因角色 | 校准状态 |
|---|---|---|---|---|
| `no_intervention` | 永不推送 | `none` | 仅记录 | — |
| `active_pull` | 仅按需 L1/L2 `recall` | `none` | 仅记录 | — |
| `error_pull_prompt` | 静态一句提示遇障调 `recall` | `static_prompt_only` | 仅记录 | — |
| `first_fail_push` | 首次失败 + 身份/解决/去重门（`MaxPushes=3`） | `append_only_typed_hint` (`DF-6`) | 描述/分层 | `false` |
| `repeat_fail_push` | 重复失败（同类/同实体/连续 $\ge 2$）+ `CausalPrecedentLinked` | `append_only_typed_hint` (`DF-6`) | 描述/分层 | `false` |
| `specificity_threshold_gate` | `CausalPrecedentLinked` + IDF 特异度阈值（首次 `>14.4` nats / 重复 `>8.31` nats） | `append_only_typed_hint` (`DF-6`) | 描述/分层 | **`false`** |

- **严格因果关联核验（`CausalPrecedentLinked` + `CE-08`）**：要求解决调用处于严格后继批次（`Batch > fail.Batch`），且中间变更调用 `Outcome == monitor.OK` 并与失败/成功调用存在目标实体交集或紧邻（$\le 4$ 步）源码编辑。
- **DF-6 通道绑定**：全部推送信封通过 `BuildTypedHintEnvelopeAtStep` 生成（`TTLSteps = 0`，`Origin = "cognitive_hint"`，携带完整 `SourceSessionIDs`、`FenceEpoch` 与 `EmittedAtStep`）。

---

## 3. 安全不变量与计算成本

- **安全不变量**：(1) 零权限升级（Owner 原则 #9/#10）；(2) 绝不污染 `ToolResult.Content` 或 `ReceiptNotes`（原则 #8）；(3) 跨会话提示必须具非空完整 `SourceSessionIDs` 且在真实 Engine `ID-10` 落地前保持生产阻断；(4) `OriginCognitiveHint` 绝不再索引；(5) `MaxPushes = 3/session`、每类/每血缘根至多推送 1 次。
- **计算成本**：单次病因/实体扫描 `< 0.05 ms`（零模型调用）；全量 258 TB2 会话 6 臂矩阵重放（含 `EXP-011` 全部 5 部分）耗时 `18.07 s`。

---

## 4. `EXP-011` Part 3 回顾诊断结果（非因果证明）

来源：[`exp011-results.json`](experiments/EXP-011/results/exp011-results.json)（`CORPUS-F1` TB2 全量 `258` 会话 / `14` 独立任务；证据级别：**`RETROSPECTIVE_STRATIFIED_AUDIT_ZERO_CAUSAL_EFFICACY_CLAIM`**）：

### 4.1 `note_write` 拒收分层与 `CE-17` 诚实声明
258 个 TB2 会话中共 `400` 次 `note_write`，失败 `228` 次（57.0%）：`text_exceeds_512_bytes = 104`、`cite_missing_git_or_unhashable = 100`、`cite_invalid_or_out_of_workspace_path = 22`、`other = 2`。
> [!NOTE]
> **Astra `CE-17` 约束保留**：历史报错 `"not a file in this workspace"` 无法区分“目录无 Git 仓库”与“文件缺失或不可哈希”；上述 `100` 次统一记作 `cite_missing_git_or_unhashable`，不宣称纯缺 Git 归因。

### 4.2 `DF-4` 六臂矩阵（病因仅分层，零抑制）与病因抑制消融对照

| 控制臂 | 总推送数 | 契约分层 | 探测分层 | 领域分层 | 因果关联占比 | 单次总字节 | 复利携带字节 | 若启用旧病因抑制将丢失推送 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| `no_intervention` / `active_pull` / `error_pull_prompt` | 0 | 0 | 0 | 0 | — | 0 B | 0 B | 0 |
| `first_fail_push` | 155 | 115 | 6 | 34 | 90.3% | 11,727 B | 111,748 B | `-121` |
| `repeat_fail_push` | 101 | 84 | 1 | 16 | 100.0% | 7,713 B | 63,612 B | `-85` |
| `specificity_threshold_gate` | 139 | 101 | 5 | 33 | 100.0% | 10,502 B | 100,534 B | `-106` |

*(注：因 `OPUS-ECA-07` 修复，原被误判为契约错的 1 条 `bash` 领域失败已恢复归类至 `domain_execution`，使 `specificity_threshold_gate` 领域层由 32 变为 33。)*

---

## 5. 已知限制与待 `EXP-002-R` 证伪的问题

1. **离线无法测反事实净收益**：上述全部数字均为静态历史回放统计，**不能证明推送比静默或 `error_pull_prompt` 更好**；
2. **特异度阈值未在线校准**：`14.4 / 8.31` nats 仅为预注册启发式起点，必须由 [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md) 配对分叉实验检验 `inject_hint` vs `silent_control` vs `placebo_hint`；
3. **跨会话无效先例抑制**：如何在真实在线流中识别反复被忽视或导致回归的高频先例，待在线数据出现后再设计，不提前过度工程化。
