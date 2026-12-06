# EXP-010：ECA L1–L4 离线受控实验、消融与反例验证套件

- **状态**：**已完成（零付费模型调用）**。执行时间：`2026-12-02T07:48:38Z`，总耗时 `6.72 s`
- **代码锚点**：`internal/cogevo/cmd/eca-exp/main.go`（Commit `ee39735aa4ed45029b530c510a506cca3362ab88`）与 `internal/cogevo/eca/`（Commit `c7b16ce308a781dfed2705d4f4f5a70ef48e7079`）
- **原始聚合结果**：[`EXP-010/results/exp010-results.json`](EXP-010/results/exp010-results.json)
- **只读冻结语料**：`CORPUS-F1`（`/Users/tangxingpeng/IdeaProjects/me/LumenCortex/archives/cogevo-corpus-f1-20261202`，`MANIFEST.sha256 = 1344889d7d4f88304e6aad7144d0ae3d2ceeaddacb27ce24d2ddd3ee6eb5729c`）

> [!CAUTION]
> **严格证据边界声明（响应 Astra `CE-01/02/10/18` 与 Phase 4 §§6/7/9）**：
> 1. **Part 1 与 Part 3 的 TB2 数据指标均为 `RETROSPECTIVE_DIAGNOSTIC_ON_CORPUS_F1_NO_NEW_TEST_TUNING`**：因为 `CORPUS-F1` 已被早期实验（`EXP-001/003/005/006/008`）分析过，这里绝不宣称独立测试集确认，且未在观测 `test` 分割后调参；
> 2. **Part 2、Part 4 与 Part 5 的合成/仿真实验属于 `ALGORITHM_CORRECTNESS_ONLY_NOT_PRODUCTION_EFFICACY`**：证明的是算法不变量、隐私覆盖、KV-Cache 成本机制、契约一致性与数学反例，**绝不等于真实生产有效率**；
> 3. **全部在线因果效用（NEVI 反事实收益、模型对尾槽提示的采纳率、跨会话 Schema 迁移真实胜率）均为 `UNPROVEN`**，须留待 [`EXP-002-R`](EXP-002-R-cognitive-control-and-learning.md)（当前 `NOT_READY`）验证；
> 4. **历史 7 份 WAL 变异 DB**：继续保持永久 `UNVERIFIABLE` 标签，本实验以严格只读方式读取冻结克隆 `CORPUS-F1`，不触碰任何历史源库。

---

## 1. 实验设计总览（五部分受控消融与反例）

| 部分 | 测试对象 | 数据集与样本量 | 验证层级 | 核心对比基线 |
|---|---|---|---|---|
| **Part 1** | L1 有界读取截断修复（`CE-03`）、内存预算降级（`CE-13`）、纯 Go `GitBlobSHA1`（`ID-08`） | `CORPUS-F1` TB2 全量 >4 KiB 长单元（`N = 403`）+ 新鲜 32 KiB 合成长输出（`N = 100`） | L1 算法 + 回顾 L2 | 传统头 4 KiB 盲截断 vs. ECA 命中居中 4 KiB 视窗 |
| **Part 2** | L2 多源理由维护与隐私-逻辑正交分离（`CE-09`、Phase 4 §6） | 8 种图机制 × 每机制 100 随机实例（共 `800` 独立测试案例） | L1 算法与不变量 | `flat_conjunctive_belief_recheck` vs. `naive_dnf_without_privacy` vs. `simple_direct_source_counter` vs. **`eca_bounded_dnf_with_privacy`** |
| **Part 3** | L3 六臂控制矩阵、`note_write` 拒收分层（`CE-17`）与四轴软完成接地 | `CORPUS-F1` TB2 全量 `258` 会话（含 `101` 已完成带 Reward 会话：`35` R0 / `66` R1） | 回顾诊断（L2） | §7 全部 6 臂对照 + R0 vs. R1 迭代周期与完成接地对比 |
| **Part 4** | 类型化认知提示通道 6 项硬不变量审计 + 前缀 KV-Cache 经济学仿真（Phase 4 §8） | 合成 `note_write` + 跨会话撤销/删除审计；40 轮 TB2 规模 & 200 轮 OMP 规模（DeepSeek 10:1 缓存定价） | L1 不变量 + 经济学仿真 | `legacy_hook_append` vs. `mid_prefix_ephemeral_ttl` vs. `immutable_typed_side_notice` vs. **`uncached_tail_typed_hint`** |
| **Part 5** | L4 `DiagnosticRepairSchema` 迁移、探针消歧、`ExperienceProposal` 契约兼容与辛普森悖论混淆反例（Phase 4 §9） | 20 个路径漂移/症状别名场景 + 5 种子 × 400 轮难度混淆实验 | L1 契约 + 统计反例 | LC 精确参数宏 vs. `DiagnosticRepairSchema`；观察胜率选择器 vs. 干预式 `Beta-UCB` |

---

## 2. 逐部分核心实验结果

### Part 1 — L1 居中 4 KiB 读取与内存/哈希验证（修复 `CE-03` / `CE-13` / `ID-08`）

| 指标 | 传统 Head-4 KiB 截断 | ECA Centered-4 KiB (`ProjectBoundedRead`) | 理想 64 KiB 无截断 |
|---|---:|---:|---:|
| 真实 TB2 长输出（`> 4 KiB`，`N = 403`）尾部关键线索保留率 | **0.0%** (`0/403`) | **89.8%** (`362/403`) | — |
| 合成 32 KiB 长日志（`N = 100`）命中可见率 | **0.0%** (`0/100`) | **100.0%** (`100/100`) | 100.0% (`100/100`) |
| 内存硬上限触发优雅降级（`degradedBudgetGracefulPass`） | — | **`true`** | — |
| 纯 Go `GitBlobSHA1` 与 `git hash-object` 一致性（`pureGoGitBlobParityPass`） | — | **`true`** | — |

**结论**：头 4 KiB 盲截断在长日志尾部报错上彻底失效（0%），居中 4 KiB 视窗在零额外字节预算下将真实 TB2 尾部线索保留率提升至 89.8%（剩余约 10% 为单行跨度超出 4 KiB 窗口的极端输出，通过 `ExactLocator` 跳转原文完整读取）。

---

### Part 2 — L2 四算法对比与隐私-逻辑正交性（`800` 图测试案例）

| 测试机制（每项 100 例） | 扁平合取 `belief.Recheck` | 无隐私分离纯 DNF（自我否决） | 简化直连源计数器 | **`eca_bounded_dnf_with_privacy`** |
|---|---:|---:|---:|---:|
| 单子句基线 | 1.00 | 1.00 | 1.00 | **1.00** |
| 多源独立逻辑漂移 | **0.00** | 1.00 | 1.00 | **1.00** |
| 共享菱形依赖传播 | 1.00 | 1.00 | **0.00** | **1.00** |
| 对称矛盾与反证检测 | **0.00** | 1.00 | **0.00** | **1.00** |
| 循环依赖有根性 | 1.00 | 1.00 | **0.00** | **1.00** |
| 版本漂移检测 | 1.00 | 1.00 | 1.00 | **1.00** |
| 孤儿观察与空支撑安全（`CE-09`） | **0.00** | 1.00 | 1.00 | **1.00** |
| **隐私撤销强制覆盖（Phase 4 §6）** | **0.00** | **0.00（隐私越权！）** | 1.00 | **1.00** |
| **组合爆炸硬上限守卫（8×6）** | `false` | `false` | `false` | **`true`** |

**结论**：直接证实了 Carbon 自省纠偏 `S-2`——任何未将隐私血缘从逻辑 DNF 中独立拆分的方案在多源场景下都会产生 **100% 隐私越权**；仅 `EvalBoundedDNFWithPrivacy` 同时满足全部 8 项逻辑/隐私不变量与组合上界约束。

---

### Part 3 — L3 六臂控制矩阵、`CE-17` 拒收分层与四轴软完成接地（TB2 258 会话回顾诊断）

1. **`note_write` 拒收原因分层（`CE-17`）**：`400` 次总调用中 `228` 次失败（`57.0%`）：
   - `text_exceeds_512_bytes`：`104`（45.6%）
   - `cite_missing_git_or_unhashable`：`100`（43.9%）
   - `cite_invalid_or_out_of_workspace_path`：`22`（9.6%）
   - `other`：`2`（0.9%）
2. **六臂推送结构诊断**：
   - `no_intervention` / `active_pull` / `error_pull_prompt`：均为 `0` 推送（零动态字节）；
   - `first_fail_push`：`155` 推送（`115` 契约自诊断 + `6` 环境探测 + `34` 领域执行；因果关联 `90.3%`；复利携带 `111,748 B`）；
   - `repeat_fail_push`：`15` 推送（`0` 契约 / `0` 探测 / `15` 领域执行；因果关联 `100%`；复利携带 `14,073 B`，-87.4%）；
   - `nevi_proxy_gate`：`32` 推送（`0` 契约 / `0` 探测 / `32` 领域执行；因果关联 `100%`；复利携带 `37,639 B`，-66.3%）；
   - 所有臂的反事实效用明确标为 **`UNPROVEN_OFFLINE_REQUIRES_EXP002R`**。
3. **四轴软完成接地诊断（101 个带 Reward 已完成会话：`35` R0 vs `66` R1）**：
   - **`meanIterativeEditCycles`**：R0 = `6.15` vs. **R1 = `6.25`**（证实成功任务比失败任务更常多轮迭代，不可拦截正常迭代！）；
   - `softHintAdvised`：R0 = `26/35 (74.3%)` vs. R1 = `33/66 (50.0%)`（同时暴露静态 `reECAVerify` 正则在 R1 上有 50% 误触，需在 `EXP-009` 校准且不能升级硬门禁）；
   - `trailingDomainFail`：R0 = `3/35 (8.6%)` vs. R1 = `1/66 (1.5%)`（高特异性候选）；
   - `hardBlocksInjected`：**`0`**。

---

### Part 4 — 类型化提示通道 6 项不变量与 KV-Cache 成本悖论（DeepSeek `$0.30 / $0.03` 10:1 定价）

| 通道方案 | 6 项硬不变量 | 40 轮提示字节 | 40 轮缓存失效 | **40 轮 ΔUSD** | 200 轮缓存失效 | **200 轮 ΔUSD** |
|---|---|---:|---:|---:|---:|---:|
| `legacy_hook_append` | **FAIL (1/6)** | 47,400 B | 5 | `+$0.026684` | 24 | `+$0.563124` |
| `mid_prefix_ephemeral_ttl`（自我否决 `S-3`） | PASS (6/6) | 1,680 B | **3** | **`+$0.000727`** | 3 | `+$0.000727` |
| `immutable_typed_side_notice`（备选） | PASS (6/6) | 22,120 B | 0 | `+$0.000254` | 0 | `+$0.001044` |
| **`uncached_tail_typed_hint`（唯一推荐）** | **PASS (6/6)** | **1,680 B** | **0** | **`+$0.000144`** | **0** | **`+$0.000144`** |

**关键反直觉发现（`S-3`）**：40 轮会话下，`mid_prefix_ephemeral_ttl` 发送的提示字节比 `immutable_typed_side_notice` 少 **13 倍**（`1,680 B` vs `22,120 B`），但由于 3 次到期删除破坏了前缀 KV-Cache，实际账单反而贵 **2.86 倍**（`$0.000727` vs `$0.000254`）！唯有将瞬态 TTL 视图严格放在最终缓存断点之后的 **`uncached_tail_typed_hint`** 才实现字节与美元双最优（200 轮较 `legacy_hook_append` 便宜 **3,911 倍**）。

---

### Part 5 — L4 `DiagnosticRepairSchema` 与辛普森悖论混淆反例

- **9–16 步完美轨迹死锁确认**：`lcExactMacro9To16StepDeadlockConfirmed = true`；
- **20 场景路径漂移迁移率**：LC 精确参数宏 = **`0.0%`** vs. ECA `DiagnosticRepairSchema` = **`100.0%`**；
- **症状别名探针安全弃权率**：**`100.0%`**；
- **`knowledge.ExperienceProposal.Validate()` 原生契约兼容率**：**`100.0%`**（零第二学习存储）；
- **反例 `AvoidWhen` 窄化 + 零自动删旧**：**`true`**；
- **辛普森悖论混淆基准（5 种子 × 400 轮）**：历史观察胜率（Schema A `73.75%` vs Schema B `59.0%`）在 **5/5 种子中全部误选真实有害（`-0.15`）的 Schema A**；干预式 `Beta-UCB` 在 **5/5 种子中全部收敛至真实有益（`+0.25`）的 Schema B**（后验均值 `0.7382` vs `0.3333`，regret `0.0105`）。

---

## 3. 完整复现命令（零付费、纯只读离线）

```bash
cd /Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca

# 1. 验证单元测试、竞争检测与静态分析
go vet ./internal/cogevo/...
go test -race -count=1 ./internal/cogevo/...

# 2. 校验只读冻结语料清单 SHA-256
shasum -a 256 /Users/tangxingpeng/IdeaProjects/me/LumenCortex/archives/cogevo-corpus-f1-20261202/MANIFEST.sha256

# 3. 端到端重跑 EXP-010 并比对聚合输出
go run ./internal/cogevo/cmd/eca-exp \
  -corpus-root /Users/tangxingpeng/IdeaProjects/me/LumenCortex/archives/cogevo-corpus-f1-20261202 \
  -out docs/cognitive-evolution/experiments/EXP-010/results/exp010-results.json
```
