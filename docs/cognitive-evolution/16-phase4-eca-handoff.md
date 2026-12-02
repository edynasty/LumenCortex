# 16 — Phase 4 ECA 冻结候选与双独立审核交接包（供 Opus 5.5 xhigh & Astra 6.1 审查）

- **阶段**：LumenCortex Cognitive Evolution — Phase 4（ECA 理论整合、架构设计与核心算法研发）
- **主导架构师与主实施者**：Gemini Carbon
- **独立审校对象**：**Claude Opus 5.5 xhigh**（理论与架构演进复审）、**Astra 6.1**（工程缺陷、方法学与集成安全审计）
- **实施分支与隔离 Worktree**：`research/cognitive-eca` @ `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca`
- **冻结发布限制**：**本阶段不授权正式生产启用、合并、推送或发布**（所有提交仅留存在本地隔离 worktree `wt/cognitive-eca`）

---

## 1. 基线溯源与分层提交清单（可独立 Cherry-Pick 审查）

### 1.1 完整保留、零改动的上游与历史审查基线
| 角色 | 仓库 / Worktree | 分支 / 状态 | 冻结 SHA |
|---|---|---|---|
| Core 生产基线 | `LumenCortex-Core` | `main` | `d0e631d4830ee82b2f1e91bc1367e8b1915928da` |
| Opus 原研究基线 | `wt/cognitive-evolution` | `research/cognitive-evolution` | `ae33f58ab989bd7b2dd4e3259d9bd65f4096c190`（tree `f90e8579cc43a9ccbf2610caa61d6e35bff4364f`） |
| Carbon 独立理论审查 | `wt/cognitive-evolution-carbon-review-ae33f58` | `review/cognitive-evolution-carbon-ae33f58` | `863df4fa1df02b6b8779713045c5ed75b9971f51` |
| Astra 独立工程审计 | `wt/cognitive-evolution-astra-audit-ae33f58` | detached `ae33f58a` | 11 份报告 + `PACKAGE.sha256`（未修改） |
| Core 2.0 Host Platform | `feat/core-host-contract-v1` | 最新实测 HEAD | `9ccc20075de0f07d472e2d250348a4cb66df616c`（零冲突验证通过） |

### 1.2 `research/cognitive-eca` 严格分层提交序列（相对 `ae33f58a`）

> 遵循 Phase 4 §11 硬要求：**真实工程缺陷修复提交与 ECA 理论原型提交彻底分离**，审校者可在不引入任何 ECA 设计的情况下单独核验或抽取 Commit 1 的纯工程修复。

| 提交序 | Commit SHA | 范围 | 内容摘要 |
|---|---|---|---|
| **Commit 1** | `4feaf0177d5dbb7ee0b522d3d6cf7372b79f4af9` | `internal/cogevo/`（不含 `eca/`） | **纯工程缺陷修复**：`CE-03`（`CallID`/`Ordinal`/`ExactLocator`/真最大 `LastSeq`）、`CE-05`（按类型独立 RNG）、`CE-06`（`mrows.Err()` + 严格失败闭环 `NewStrictLineage`）、`CE-07`（补齐 8 个只读工具 + `Mode{ResetOnOK, IgnoreDenied}` + `DiagnosticClass`）、`CE-08`（严格后继 `Batch` + `change.Outcome == OK` + 填充 `p.Res`）、`CE-13`（$O(V+E)$ `inComp` map）、`CE-15`（无损 `json.Decoder.UseNumber()`）+ 5 个回归测试文件 |
| **Commit 2** | `c7b16ce308a781dfed2705d4f4f5a70ef48e7079` | `internal/cogevo/eca/` | **ECA L1–L4 核心 Go 算法原型与类型化通道**：`l1_navigator.go`、`l2_epistemic.go`、`l3_metacog.go`、`hint_channel.go`、`l4_learning.go` + `eca_test.go`（5 大测试套件全 `-race` 通过） |
| **Commit 3** | `ee39735aa4ed45029b530c510a506cca3362ab88` | `internal/cogevo/cmd/eca-exp/`, `EXP-010/results/` | **受控离线、消融与反例实验套件 `EXP-010`**：端到端 `6.72 s` 零付费实测 + `exp010-results.json` 原始聚合产物 |
| **Commit 4** | `d590f645e468dff5137163128d55fa91e6c0198b` | `docs/cognitive-evolution/` | **全套 Phase 4 设计、台账、实验与决策文档**：`01/04/05/06/07/08/09/10/11/12/13/14/15` + `decisions/README.md` + `EXP-010` 报告 + `EXP-002-R` 协议（保持 `EXP-002` 为 `NOT_READY`） |
| **Commit 5** | `HEAD`（本交接提交；用 `git rev-parse HEAD HEAD^{tree}` 核验） | `docs/cognitive-evolution/{README,16-phase4-eca-handoff}.md` | 冻结交接包与目录索引 |

---

## 2. 交付件完备性地图（全部 11 项核心文档含 §3 全部 11 要素）

| 交付类别 | 文件路径 | 核心审查重点 |
|---|---|---|
| **双审查统一响应台账** | [`11-dual-review-response-ledger.md`](11-dual-review-response-ledger.md) | 逐条处置 Astra 全部 18 项 Finding（`CE-01..CE-18`）、§10 7 项源码复核、Carbon 5 项自我纠偏（`S-1..S-5`）与 6 项冲突裁决 |
| **理论基础与证据分级** | [`01-theoretical-foundations.md`](01-theoretical-foundations.md) | 新增 §7 ECA 规范理论层 + `ANALOGY / HYPOTHESIS / OFFLINE_PROTOTYPED / UNPROVEN` 严格分级表（`CE-18`）+ 原则 `P11–P13` |
| **ECA 统一架构与七领域映射** | [`04-target-architecture.md`](04-target-architecture.md) | 四层认知闭环、7 领域 ↔ ECA 能力映射、Keep/Simplify/Replace/Defer 处置表 |
| **L1 证据导航规范** | [`05-memory-architecture.md`](05-memory-architecture.md) | 三级导航、`Query→Locate→Authorize→Read→Interpret→Verify`、居中 4 KiB（`0% → 89.8%`）、原子围栏切换、纯 Go `GitBlobSHA1` |
| **L2 认识论状态与多源维护** | [`09-belief-revision.md`](09-belief-revision.md) | 4 算法对比、`EvalBoundedDNFWithPrivacy`（8×6 硬界 + `ObsExists` + **正交严格合取隐私传播**） |
| **L3 注意力与 NEVI 框架** | [`06-attention-architecture.md`](06-attention-architecture.md) | 完整 6 臂矩阵、三分病因、`CE-17` `note_write` 拒收分层、明确标注 `ProxyCalibrated=false` |
| **L3 元认知与软完成接地** | [`10-metacognition.md`](10-metacognition.md) | 四轴正交状态、`BlocksCompletion=false`、正常迭代反例证明（`6.25` vs `6.15`）、诚实暴露 `reECAVerify` 50% 误触 |
| **类型化认知提示通道** | [`08-typed-cognitive-hint-channel.md`](08-typed-cognitive-hint-channel.md) | 4 通道对比、6 项硬不变量、`ID-10` 阻断门控、**KV-Cache 成本悖论（自我否决中段 TTL，推荐无缓存尾部槽）** |
| **L4 诊断-修复模式学习** | [`07-learning-architecture.md`](07-learning-architecture.md) | 七步学习闭环、零第二存储复用 `ExperienceProposal`（100% 校验兼容）、只读探针消歧、辛普森悖论 5/5 反例证明、零自动淘汰/零自动高危 |
| **治理、方法学、Core 2.0 集成与路线图** | [`12-governance-and-safety.md`](12-governance-and-safety.md), [`13-experiment-methodology.md`](13-experiment-methodology.md), [`14-core-2.0-integration.md`](14-core-2.0-integration.md), [`15-implementation-roadmap.md`](15-implementation-roadmap.md) | 规则 `G9–G13`、`CE-01/02` 方法防线、`ID-11..ID-14`、与最新 `feat/core-host-contract-v1` 零冲突验证 |
| **决策台账与实验协议** | [`decisions/README.md`](decisions/README.md), [`EXP-010`](experiments/EXP-010-eca-l1-l4-offline-validation.md), [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md), [`EXP-002`](experiments/EXP-002-memory-in-the-loop.md) | 对齐规范 `D-01..D-07` + 新增 `D-08..D-10` + `LD-14..LD-20`；`EXP-002` 与 `EXP-002-R` 均显式保持 **`NOT_READY`** |

---

## 3. 校验摘要与一键离线复现命令

### 3.1 关键制品 SHA-256
- `CORPUS-F1/MANIFEST.sha256`：`1344889d7d4f88304e6aad7144d0ae3d2ceeaddacb27ce24d2ddd3ee6eb5729c`
- `docs/cognitive-evolution/experiments/EXP-010/results/exp010-results.json`：`42de3b7f6205c8d7a0e101555e58c81efa60216092d438813bcb32f2019b0cb5`

### 3.2 审校者一键复现与边界核查脚本（零网络、零付费）

```bash
cd /Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-eca

# 1. 核验冻结 Commit SHA 与 Tree SHA
git rev-parse HEAD HEAD^{tree}
git log --oneline ae33f58..HEAD

# 2. 核验相对 ae33f58 零共享生产文件改动（应为空输出！）
git diff --stat ae33f58..HEAD -- ':!internal/cogevo' ':!docs/cognitive-evolution'

# 3. 核验与 Core 2.0 Host Platform 最新主线零合并冲突
git merge-tree --write-tree feat/core-host-contract-v1 HEAD

# 4. 静态分析与竞态全量单测（全部 10 个包 PASS）
go vet ./internal/cogevo/...
go test -race -count=1 ./internal/cogevo/...

# 5. 校验冻结语料清单与重跑 EXP-010（约 6.7 s，纯只读离线）
shasum -a 256 /Users/tangxingpeng/IdeaProjects/me/LumenCortex/archives/cogevo-corpus-f1-20261202/MANIFEST.sha256
go run ./internal/cogevo/cmd/eca-exp \
  -corpus-root /Users/tangxingpeng/IdeaProjects/me/LumenCortex/archives/cogevo-corpus-f1-20261202 \
  -out /tmp/exp010-repro-check.json
```

---

## 4. 诚实非声明（Explicit Honest Non-Claims）与主动自我纠偏

为避免任何夸大或误读，本交接包明确声明 Phase 4 **不宣称**以下结论：

1. **不宣称任何在线任务成功率或因果收益**：NEVI 反事实效用、模型是否真正跟随类型化尾槽提示、软完成提示是否降低虚假完成、以及 L4 `DiagnosticRepairSchema` 在真实模型跨会话任务上是否带来净迁移收益，**全部保持 `UNPROVEN`**，必须等待 `EXP-002-R` 在 Owner 批准后实测裁决；
2. **不宣称合成 100% 准确率等于生产有效率**：`EXP-010` Part 2（800 图用例）与 Part 5（20 场景 + 辛普森悖论）仅证明算法不变量、隐私覆盖、契约兼容与混淆反例成立，**不是生产泛化证据**；
3. **不宣称 `CORPUS-F1` 回顾指标为独立测试集确认**：`EXP-010` Part 1/3 运行在既有分析语料 `CORPUS-F1` 上，严格标为 `RETROSPECTIVE_DIAGNOSTIC`；历史 7 份 WAL 变异 DB 继续永久标为 `UNVERIFIABLE`；
4. **不宣称 `EXP-002` 或 `EXP-002-R` 已可立即开跑**：两者均明确处于 **`NOT_READY`**，须先关闭双独立审查与本地硬请求闸门回环自测（`CE-12`）；
5. **不隐藏自身方案的自我推翻与弱点**：本阶段已主动推翻 Carbon Phase 3 的两项初版构想（`S-2` 无隐私分离纯 DNF、`S-3` 中段瞬态 TTL 槽缓存击穿陷阱），并公开暴露了 L3 `reECAVerify` 静态正则在 `reward=1` 上的 50% 误触缺陷（建议默认仅考察高特异性 `trailing_domain_failure` 软提示）。
