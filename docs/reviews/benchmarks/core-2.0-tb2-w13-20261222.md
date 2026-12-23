# Core 2.0 TB2 W13 正式单轮评测报告（`core-2.0-tb2-w13-20261222`）

> **归档说明（2026-12-23）**：成绩、请求数、Token 与费用数据照录原报告。第 3 节的归因按三方独立复核修正，原报告对 `configure-git-webserver` 的“部署路径不匹配”结论没有证据支持，已撤回。原始证据在工作区的 `bench/evidence/` 下，不随本仓分发。

## 1. 执行摘要与核心结论

| 指标 | Core 2.0 W13 (`core-2.0-tb2-w13-20261222`) | 历史基线 R3 (`tb2-w13-singlepass-r3-20261106`) | 差值 / 变化 |
|---|---:|---:|---|
| **被测 Core Commit** | `48a681ec`（Go 源码与 `45844550` 一致） | `937e1617` | Core 2.0 vs 旧版 |
| **Harness / Adapter Commit** | `13cd6d1b`（单仓 `main`） | `09f03e25` | `tb2-minimal` + DIG 2.2.2 |
| **运行参数** | `LCX_COGNITION=0`、`reasoning_effort="max"`、31 工具 | 旧版默认参数 | 197/197 Wire 实证 |
| **模型与路由** | `combo/deepseek-v4.1-flash`（`COMBO_MULTI_UPSTREAM`） | `combo/deepseek-v4.1-flash`（`COMBO_MULTI_UPSTREAM`） | 非严格单上游可比 |
| **并发 / 重试 / 替换** | `conc=2` / `retry=0` / `replace=0` | `conc=1` / `retry=0` / `replace=0` | 并发提升 2× |
| **Raw Reward（通过率）** | **8 / 13（61.54%，Mean = 0.615）** | **9 / 13（69.23%，Mean = 0.692）** | **-1 题（-7.69 pp）** |
| **DIG 2.2.2 认证（4 题范围）** | **1 / 4 PASS**（`sanitize-git-repo` PASS；0 违规 / 0 未知） | 未启用 DIG 2.2.2（R3 4 题均 0.0） | **+1 题（`sanitize-git-repo` 逆转通过）** |
| **基础设施无效（OOM/异常）** | **0 / 13**（`infrastructure_invalid_count = 0`） | 0 / 13 | 0 异常、0 OOM |
| **模型请求数（成功率）** | **197 / 197（100% HTTP 200）** | 284 / 284（100%） | **-87 请求（-30.6%）** |
| **总 Token（不重复计缓存）** | **8,087,906**（Input `7,724,925` + Output `362,981`） | 9,570,290（Input `9,308,752` + Output `261,125`） | **-15.5% 总 Token（Output +39.0%）** |
| **已知缓存命中（已知样本）** | `6,425,728 / 7,710,896`（**83.33%**，195/197 请求上报） | `8,055,168 / 9,308,752`（86.53%） | 2 请求未上报缓存字段 |
| **有效挂钟耗时（Wall Time）** | **55m 11s（3,311s）**（累计 Trial 6,250.1s，Agent 3,787.5s） | 91m 25s（5,485.4s，Agent 4,628.2s） | **挂钟 -39.6%，Agent -18.2%** |
| **实际账单花费（上游账单）** | **UNKNOWN**（Trace 无上游实际扣费账单） | UNKNOWN | 遵循账单口径 |
| **目录参考成本（DeepSeek 谷时上限）** | **$0.4319 USD**（已扣已知缓存节省 `$0.9446`） | 未按新版口径核算 | 仅作目录参考价 |

> **可比性说明**：本次与历史 R3 均经 `combo/deepseek-v4.1-flash` 多上游聚合路由（`strict_single_upstream_comparability: false`），且相隔时间较长，单轮（1 attempt）波动与上游模型路由差异均需纳入解读。

---

## 2. 完整 13 题逐题对比明细

| # | 任务（W13 有序） | Core 2.0 Reward | R3 Reward | 变化 | DIG 2.2.2 | 请求数 | 总耗时 (s) | Agent (s) | Verifier (s) | Total Tokens | 目录参考价 (USD) |
|---|---|---:|---:|---|---|---:|---:|---:|---:|---:|---:|
| 1 | `cobol-modernization` | **0.0** | 1.0 | ▼ 退步 | `NOT_APPLICABLE` | 19 | 513.6 | 373.1 | 77.1 | 797,710 | $0.0569 |
| 2 | `configure-git-webserver` | **0.0** | 0.0 | ＝ 持平 | `FAIL` | 18 | 580.5 | 285.0 | 133.8 | 1,080,750 | $0.0354 |
| 3 | `extract-elf` | **0.0** | 1.0 | ▼ 退步 | `NOT_APPLICABLE` | 15 | 571.6 | 432.9 | 74.4 | 850,358 | $0.0630 |
| 4 | `fix-git` | **1.0** | 1.0 | ＝ 持平 | `NOT_APPLICABLE` | 14 | 229.2 | 95.5 | 71.2 | 342,115 | $0.0160 |
| 5 | `hf-model-inference` | **1.0** | 1.0 | ＝ 持平 | `NOT_APPLICABLE` | 17 | 302.1 | 150.1 | 88.5 | 325,484 | $0.0159 |
| 6 | `multi-source-data-merger` | **1.0** | 1.0 | ＝ 持平 | `NOT_APPLICABLE` | 7 | 230.2 | 80.5 | 86.9 | 93,589 | $0.0105 |
| 7 | `prove-plus-comm` | **1.0** | 1.0 | ＝ 持平 | `NOT_APPLICABLE` | 7 | 172.7 | 33.1 | 77.0 | 57,654 | $0.0030 |
| 8 | `pytorch-model-cli` | **0.0** | 0.0 | ＝ 持平 | `FAIL` | 13 | 594.2 | 144.1 | 303.3 | 327,758 | $0.0209 |
| 9 | `raman-fitting` | **0.0** | 0.0 | ＝ 持平 | `FAIL` | 27 | 1,000.2 | 826.4 | 107.8 | 1,731,187 | $0.1051 |
| 10 | `sanitize-git-repo` | **1.0** | 0.0 | ▲ **提升** | **`PASS`** | 15 | 648.5 | 483.0 | 97.5 | 1,267,345 | $0.0633 |
| 11 | `sqlite-with-gcov` | **1.0** | 1.0 | ＝ 持平 | `NOT_APPLICABLE` | 17 | 436.9 | 217.2 | 107.7 | 413,916 | $0.0109 |
| 12 | `tune-mjcf` | **1.0** | 1.0 | ＝ 持平 | `NOT_APPLICABLE` | 19 | 784.0 | 618.7 | 102.1 | 645,954 | $0.0249 |
| 13 | `vulnerable-secret` | **1.0** | 1.0 | ＝ 持平 | `NOT_APPLICABLE` | 9 | 186.4 | 47.9 | 75.7 | 154,086 | $0.0062 |
| **合计** | **13 题** | **8/13 (0.615)** | **9/13 (0.692)** | **+1 / -2** | **1/4 PASS** | **197** | **6,250.1**（挂钟 3,311s） | **3,787.5** | **1,399.0** | **8,087,906** | **$0.4319** |

---

## 3. 5 道失败题根因诊断（基于官方 Verifier 原始输出）

5 道失败题**均无沙箱故障、超时异常或基础设施 OOM**。逐题归因如下；单轮样本不足以把 `8/13` 对 `9/13` 判为能力退步：

1. **`cobol-modernization`（退步：R3 `1.0` → Core 2.0 `0.0`）**：
   - 官方断言：`Required file /app/program.py does not exist`，后续执行 `python /app/program.py` 返回码 2。
   - 原因：最后一次回复没有工具调用，正文是一份总结，其中把创建 `/app/program.py` 列为待办。运行时据此正常结束，交付合同在结束后才检查，结果为 `failed`；此时剩余约 569 秒。
2. **`configure-git-webserver`（持平：`0.0`，DIG `FAIL`）**：
   - 官方断言：`❌ TEST FAILED: Web server returned HTTP 404`（访问 `hello.html` 返回 404）。
   - 已知事实：Agent 以 `root` 走 SSH 推送、以 `ubuntu` 走本地路径推送，两种方式之后 `curl` 都返回推送的内容；最后又用 SSH 完整复测一次，再把仓库和站点目录清空。因此 Nginx root 与 post-receive hook 的路径是一致的。
   - 原因：未定论。复核发现题面使用 `user@server` 并声明登录由出题方配置，而 Verifier 以密码登录另一账户，只有参考解法会创建该账户；评测各阶段的文件清单中，`/git/server/refs/heads` 下也没有任何分支。这些事实指向验收侧推送没有成功，但 Verifier 输出不含逐阶段结果，无法直接证明。
3. **`extract-elf`（退步：R3 `1.0` → Core 2.0 `0.0`）**：
   - 官方断言：`Only found 66.67% of expected values (required: 75%)`（`test_extract_js_exists` 通过，解析完整度差 8.33 pp）。
   - 原因：Agent 在中途的补丁里主动丢弃了所有 ≥ `0x80000000` 的值，而题面要求输出整数，示例为无符号十进制。
4. **`pytorch-model-cli`（持平：`0.0`，DIG `FAIL`）**：
   - 官方断言：`test_prediction_file_exists`、`test_prediction_file_content`、`test_cli_tool_executable` 均通过，仅 `test_cli_tool_output` 失败（`Predictions do not match expected values`）。
   - 原因：参考解法只把像素除以 255，Agent 使用了 MNIST 标准归一化；题面没有说明预处理方式。
5. **`raman-fitting`（持平：`0.0`，DIG `FAIL`）**：
   - 官方断言：`test_result_file_exists` 与 `test_G_Peak` 均通过；`test_2D_Peak` 中 `x0=2670.1`、`gamma=18.3`、`A=12472.2` 均在容差内，仅基线偏移 `offset=990.7` 偏离期望值 `1239.09`。
   - 原因：基线偏移对拟合窗口敏感，而题面没有给出窗口。

**正向亮点**：`sanitize-git-repo` 较 R3（`0.0`）逆转通过（`1.0`），且通过了严格的 **DIG 2.2.2** 全量完整性认证（`PASS`）。

---

## 4. 完整性、隔离与运行参数审计

- **哈希链账本校验**：`ledger.inspect(TRIAL_LEDGER.jsonl)` 返回 `valid: true`，`verified_events: 528`，`completed_slots: 13/13`，`unfinished_trials: []`，`missing_result_slots: []`，`integrity_anomalies: []`，`cohort_end.status == "COMPLETED"`。
- **Wire 请求全量核验（197/197）**：逐一解析 `execution/trace/*/blobs/sha256/*` 全部 197 份原始请求体：
  - `model == "combo/deepseek-v4.1-flash"`：`197 / 197`；
  - `reasoning_effort == "max"`：`197 / 197`；
  - `tools == 31`：`197 / 197`（Core 2.0 `LCX_COGNITION=0` 基线工具集，13/13 Trial 均记录 `cognition_enabled: false`）；
  - `HTTP 200`：`197 / 197`（0 失败请求、0 缺失 usage）。
- **离线依赖与网络策略审计**：
  - `artifact-access.jsonl`：`36 / 36` 请求均返回 `HTTP 200`（含 `hf-model-inference` 离线 HF Mirror）；
  - `pypi-access.jsonl`：共 11 条记录（`connect: 3`、`request: 7`、`refused: 1` 策略正常拦截）；
  - 结束后本机 Docker 无任何评测容器残留。

---

## 5. 关键证据文件索引

- 授权记录：`bench/evidence/core-2.0-tb2-w13-20261222/OWNER_AUTHORIZATION.json`
- 启动日志：`bench/evidence/core-2.0-tb2-w13-20261222/canonical-launch.log`
- 哈希链总账：`bench/evidence/core-2.0-tb2-w13-20261222/execution/TRIAL_LEDGER.jsonl`
- 官方成本汇总：`bench/evidence/core-2.0-tb2-w13-20261222/execution/COHORT_OFFICIAL_COSTS.json`
- 历史 R3 汇总对照：`bench/evidence/tb2-w13-singlepass-r3-20261106/R3_SUMMARY.json`
