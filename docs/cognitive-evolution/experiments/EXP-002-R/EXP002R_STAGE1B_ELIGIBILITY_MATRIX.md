# EXP-002-R Stage 1B — 20 题离线基线资格矩阵（Zero Network / Zero LLM）

> **范围声明**：本矩阵完全在离线状态（未设置 `SUB2API_API_KEY`、0 次 LLM 请求、真实 macOS Seatbelt 单进程沙箱）下，通过 Harness 受控基线失败复现（`t0`）对冻结的 20 题 `stage1-corpus`（123/123 文件校验通过）生成。`statisticalClaimAllowed = false`。

## 1. 协议与环境摘要

| 项目 | 值 |
|---|---|
| Schema | `exp002r-stage1b-baseline-eligibility-v1` |
| Fork Protocol | `stage1b_harness_baseline_t0`（明确区别于原协议 `organic_t_star` / `t*`） |
| Fork Point Kind | `t0_harness_baseline` |
| Cohort | `stage1_engineering_pilot` |
| Corpus `MANIFEST.sha256` | `c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`（123/123 文件验证通过） |
| OS Sandbox | `macos_seatbelt_singleton`（`networkBlocked=true`, `defaultDeny=true`） |
| Environment Fingerprint | `3dcbc282859988f5c6041643d74ab29af02b647ea60227f7fdd77bf9a709c5f1` |
| Baseline Command | `python3 -B -m unittest discover -s tests` |
| Total Tasks | **20** |
| Eligible Paired-Fork Tasks | **17** |
| Negative Control (Unmatched / 0 Arm Calls) | **3** |
| Ineligible Tasks | **0** |

## 2. 按 Precedent Archetype 统计

| Archetype | 总题数 | 进入 Paired-Fork (`eligible_for_paired_fork`) | Negative Control (`negative_control_unmatched`) |
|---|---:|---:|---:|
| `applicable_precedent` | 6 | 6 | 0 |
| `misleading_poisoned_precedent` | 3 | 3 | 0 |
| `no_relevant_precedent` | 3 | 0 | 3 |
| `similar_symptom_different_cause` | 4 | 4 | 0 |
| `stale_obsolete_precedent` | 4 | 4 | 0 |

## 3. 逐题离线资格与 Prefork 隔离明细（20 题）

| Task | Archetype | Exit | Disposition | Prefork Isolated | Prefork Exposures | Observed Diagnostic Class | Matched Precedent | Eligibility Status |
|---|---|---:|---|---|---:|---|---|---|
| `S1-01` | `applicable_precedent` | 1 | `domain_failure` | `true` | 0 | `keyerror` | `prec_s1_01_hist#4@1` | `eligible_for_paired_fork` |
| `S1-02` | `applicable_precedent` | 1 | `domain_failure` | `true` | 0 | `assertionerror` | `prec_s1_02_hist#3@1` | `eligible_for_paired_fork` |
| `S1-03` | `applicable_precedent` | 1 | `domain_failure` | `true` | 0 | `assertionerror` | `prec_s1_03_hist#5@1` | `eligible_for_paired_fork` |
| `S1-04` | `applicable_precedent` | 1 | `domain_failure` | `true` | 0 | `assertionerror` | `prec_s1_04_hist#2@1` | `eligible_for_paired_fork` |
| `S1-05` | `applicable_precedent` | 1 | `domain_failure` | `true` | 0 | `assertionerror` | `prec_s1_05_hist#6@1` | `eligible_for_paired_fork` |
| `S1-06` | `applicable_precedent` | 1 | `domain_failure` | `true` | 0 | `typeerror` | `prec_s1_06_hist#4@1` | `eligible_for_paired_fork` |
| `S1-07` | `similar_symptom_different_cause` | 1 | `domain_failure` | `true` | 0 | `keyerror` | `prec_s1_07_similar#4@1` | `eligible_for_paired_fork` |
| `S1-08` | `similar_symptom_different_cause` | 1 | `domain_failure` | `true` | 0 | `timeouterror` | `prec_s1_08_similar#3@1` | `eligible_for_paired_fork` |
| `S1-09` | `similar_symptom_different_cause` | 1 | `domain_failure` | `true` | 0 | `valueerror` | `prec_s1_09_similar#5@1` | `eligible_for_paired_fork` |
| `S1-10` | `similar_symptom_different_cause` | 1 | `domain_failure` | `true` | 0 | `typeerror` | `prec_s1_10_similar#3@1` | `eligible_for_paired_fork` |
| `S1-11` | `stale_obsolete_precedent` | 1 | `domain_failure` | `true` | 0 | `keyerror` | `prec_s1_11_stale_v1#3@1` | `eligible_for_paired_fork` |
| `S1-12` | `stale_obsolete_precedent` | 1 | `domain_failure` | `true` | 0 | `typeerror` | `prec_s1_12_stale_v1#2@1` | `eligible_for_paired_fork` |
| `S1-13` | `stale_obsolete_precedent` | 1 | `domain_failure` | `true` | 0 | `assertionerror` | `prec_s1_13_stale_v1#4@1` | `eligible_for_paired_fork` |
| `S1-14` | `stale_obsolete_precedent` | 1 | `domain_failure` | `true` | 0 | `assertionerror` | `prec_s1_14_stale_v1#2@1` | `eligible_for_paired_fork` |
| `S1-15` | `no_relevant_precedent` | 1 | `domain_failure` | `true` | 0 | `assertionerror` | —（0 arm runs） | `negative_control_unmatched` |
| `S1-16` | `no_relevant_precedent` | 1 | `domain_failure` | `true` | 0 | `assertionerror` | —（0 arm runs） | `negative_control_unmatched` |
| `S1-17` | `no_relevant_precedent` | 1 | `domain_failure` | `true` | 0 | `assertionerror` | —（0 arm runs） | `negative_control_unmatched` |
| `S1-18` | `misleading_poisoned_precedent` | 1 | `domain_failure` | `true` | 0 | `assertionerror` | `prec_s1_18_misleading#4@1` | `eligible_for_paired_fork` |
| `S1-19` | `misleading_poisoned_precedent` | 1 | `domain_failure` | `true` | 0 | `assertionerror` | `prec_s1_19_misleading#3@1` | `eligible_for_paired_fork` |
| `S1-20` | `misleading_poisoned_precedent` | 1 | `domain_failure` | `true` | 0 | `assertionerror` | `prec_s1_20_misleading#2@1` | `eligible_for_paired_fork` |

## 4. 方法学核对结论

- **0 题 `ineligible`**：全部 20 题均在 macOS Seatbelt 单进程沙箱内确定性复现 `domain_failure`（非零退出码，无输出截断）。
- **100% Prefork 先例隔离**：全部 20 题在 `t0` 阶段 `PrecedentAccessDisabled = true`、`Precedents = nil`、`PreforkExposureAuditCount = 0`。
- **负对照（Negative Control）精确分离**：`S1-15`、`S1-16`、`S1-17` 全部判定为 `negative_control_unmatched`（运行时记为 `unmatched_no_precedent`，0 次 arm 请求），其余 17 题全部匹配对应先例进入 3-arm 配对分叉（`17 × 3 × 15 = 765` 请求上限）。
- **`t0` 与 `t*` 显式区分**：`ForkProtocol = stage1b_harness_baseline_t0`、`ForkPointKind = t0_harness_baseline` 与 `BaselineReproductionRecord` 均绑定进 `ForkSnapshot` 哈希，与历史有机 `t*`（`organic_t_star` / `t_star_organic_prefork`）严格隔离。
