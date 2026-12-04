# EXP-002-R：DF-8 配对分叉（Paired-Fork）在线因果验证协议与工程准入包（Research Convergence 版）

- **当前准入状态**：**`NOT_READY`（严禁发起任何付费模型调用；`AllowPaidNetwork = false` 硬锁定；`NewAdmissionProxy` 对真实上游硬返回 `ErrUntrustedUpstream`；须经 Astra & Carbon 最终定向复验通过、先获 Owner 书面批准独立前置验证 [`PROVIDER-ONLINE-VALIDATION-REQUEST.md`](EXP-002-R/PROVIDER-ONLINE-VALIDATION-REQUEST.md) 完成线上路由/计费/上界核实，并获 Owner 书面批准 [`STAGE1-OWNER-AUTHORIZATION-REQUEST.md`](EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md) 后，方可解锁 Stage 1 工程试点！）**
- **修订日期**：2026-12-03（Phase 6 吸收 Opus `P5-LOOP-07..12` 与 Astra `ADM-01..21`；Phase 7 补齐 `P6-EXP002R-01..06`；Research Convergence 补齐 `ADM-06` 真实配对分叉执行器与 20 题隔离任务仓；Stage 1 Final Admission 修复 `S1-F01..07` 与 `EXP002R-ADM-01..04`/`STAT-03`；Astra 复审修复 14 项 `A01..A14`；**Final Local Admission Closure 收尾 `RV-01`（快照恢复前零副作用契约与 `ToolSchemasSHA256` 绑定）、`RV-02`（报告显式暴露代理停机/未确定锁定/超报 Token 账务）、`EXP002R-REG-DOC-01`（$t^*$ 完整公开工具轮口径同步）、`EXP002R-REG-OBS-01` & `EXP002R-LIMIT-SINGLEPROC`（Stage 1 单进程限制显式告知与正式登记）及独立 Provider 在线验证申请**）
- **可执行组件**：
  - **真实研究态配对分叉执行器（`ADM-06` / G2 + Stage 1 Final Local Closure）**：[`internal/cogevo/exp002r/`](../../../internal/cogevo/exp002r/)（`executor.go`, `snapshot.go`, `protocol_openai.go`, `tools.go`, `proxy.go`, `procgroup.go`, `sandbox.go`, `corpus.go`, `verdict.go`, `stats.go`, `mock_provider.go`）
  - **CLI 入口**：[`internal/cogevo/cmd/exp002r-runner/main.go`](../../../internal/cogevo/cmd/exp002r-runner/main.go)（`-mode=dry-run` 保持 Phase 7 预检逐字节兼容；`-mode=mock-e2e` 运行 20 题全链路配对分叉 Mock 演练且 `O_EXCL` 硬拒绝覆盖任何已存在工件；`-mode=live` 硬拒绝非零退出）
- **Final Local Admission Closure 修订工件（详见 [`31-exp002r-final-local-closure-ledger.md`](../31-exp002r-final-local-closure-ledger.md) 与 [`32-exp002r-final-local-closure-handoff.md`](../32-exp002r-final-local-closure-handoff.md)）**：
  - **G3 20 题隔离任务仓与外部 Verifier（只读未改）**：[`EXP-002-R/stage1-corpus/`](EXP-002-R/stage1-corpus/)（`MANIFEST.sha256` SHA-256 = **`c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804`**，`123` 文件，20/20 初始/正确/作弊/超时全矩阵通过）
  - **G2 最新 v4 20 题 Mock E2E 双次独立重放产物（代码与工件冻结提交 `97226f4a` / Tree `a740d575`）**：
    - [`EXP-002-R/final-local-closure/stage1-mock-e2e-v4-a.json`](EXP-002-R/final-local-closure/stage1-mock-e2e-v4-a.json)（SHA-256 = **`0bab5321b81dde23251d5731b4872f9d457c42e3f5ab3a8772d1f4f055827d1e`**）
    - [`EXP-002-R/final-local-closure/stage1-mock-e2e-v4-b.json`](EXP-002-R/final-local-closure/stage1-mock-e2e-v4-b.json)（SHA-256 = **`42364e98b657ccc50b023f13a7da71c8af9e194fe22f4d54cc643d40975fa835`**）
    - [`EXP-002-R/final-local-closure/v3-vs-v4-diff.json`](EXP-002-R/final-local-closure/v3-vs-v4-diff.json)（SHA-256 = **`0e501f7455e58b67dc1d7b650778bed631b78b435a405aa111e1740edca16fc5`**）
    - 结果不变式：`20` 尝试 / `17` 合格分叉 / `3` 纯可观察弃权 / `51` 臂 / `246` 请求 / `293,869` Total Tokens（`278,125` 输入含 `247,865` 缓存 + `15,744` 输出）；`proxyHalted=false`, `proxyUncertainLockedTokens=0`, `proxyObservedOverrunTokens=0`, `actualCostStatus=UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING`, `supplierBillCapVerified=false`；去除 `effectiveTimeMs` 后 `v4-a == v4-b` 零漂移；较 `v3` 工作区哈希与对话前缀哈希 `0/17` 变化、完整/逻辑快照哈希 `17/17` 因新增 `ToolSchemasSHA256` 与 `bash` 单进程说明而预期更新；`referenceFixtureDriven=true`，仅证工程链路，**不代表真实模型认知收益**。
  - **独立前置审批：Provider 在线验证申请**：[`EXP-002-R/PROVIDER-ONLINE-VALIDATION-REQUEST.md`](EXP-002-R/PROVIDER-ONLINE-VALIDATION-REQUEST.md)（独立验证协议兼容性、实际模型路由、Usage/账单核实、最坏 Token 上界依据、供应商侧费用约束与最多 2 次非敏感短请求停机边界）
  - **G4 修订版 Stage 1 Owner 书面授权申请**：[`EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md`](EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md)（明确 `$15.00 USD` 仅为本地保守预留阈值而非供应商账单硬上限、Stage 1 禁用恢复 `HTTP 403 RECOVERY_DISABLED`、RV-01 恢复前契约、RV-02 停机/未确定/超报分离账务与 `EXP002R-LIMIT-SINGLEPROC` 单进程限制）
  - **历史 Mock E2E 工件（100% 原样只读保留）**：
    - Astra v3：[`EXP-002-R/astra-remediation/stage1-mock-e2e-v3-a.json`](EXP-002-R/astra-remediation/stage1-mock-e2e-v3-a.json)（SHA-256 `f697b9477904943fc6be70cbb05222cbf5d47837aa245b43681bdadcce71883c`）与 `v3-b`
    - v2：[`EXP-002-R/stage1-mock-e2e-drill-remediated.json`](EXP-002-R/stage1-mock-e2e-drill-remediated.json)（SHA-256 `41b88575a4b2ce2889f7134ca1ae350687379920e8bf553f8fce986879603a9a`）
    - v1：[`EXP-002-R/stage1-mock-e2e-drill.json`](EXP-002-R/stage1-mock-e2e-drill.json)（SHA-256 `0738593965f0ceec72fd279cbc1d8f842237016852756a71f4c542fccd0d79d7`）
- **历史冻结工件（100% 只读保留，执行器硬拒绝原地覆盖，`ADM-20`）**：
  - Phase 7：[`EXP-002-R/offline-dry-run-phase7.json`](EXP-002-R/offline-dry-run-phase7.json)（SHA-256 `bb9577e6b95aaf6b03dd1faba63d66e0b0e50a9f22e7839b2aa5644cd2250e7a`）
  - Phase 6：[`EXP-002-R/offline-dry-run-phase6.json`](EXP-002-R/offline-dry-run-phase6.json)（SHA-256 `a12d2a0ddd32527b843f3fdab072939500823474bf9dbadeac301154b1b61f6e`）
  - Phase 5：[`EXP-002-R/offline-dry-run.json`](EXP-002-R/offline-dry-run.json)（SHA-256 `9bc30c51e087927ac4c1a4f8da0bcd21804392c7ec70ab874e5e5941f5c6e1cc`）
- **模型与密钥硬规则（Owner 2026-11-02 / 2026-11-03）**：固定单模型 **`deepseek-v4.1-flash`**（DeepSeek V4.1 Flash 1017），**复用现有授权 Sub2API Key 与既有路由，严禁创建/轮换/更改任何现有 Key 的配额、过期时间或权限**；不使用 Claude；严禁触碰正式 TB2 数据集、运行器、Docker 配置或历史账本。

> [!CAUTION]
> **保持 `NOT_READY` 的四项硬准入门（G1–G4 全部留证并获 Owner 书面授权前，绝不解锁 `AllowPaidNetwork`）**：
> - **G1（双独立审核通过）**：Astra（工程与科学有效性）与 Carbon（实验理论有效性）独立审核本分支并确认无未决阻塞；
> - **G2（研究态配对分叉执行器与隔离边界）**：已完成 `internal/cogevo/exp002r/` 真实隔离执行器、14 项请求/Token/故障硬门禁与 20 题 Mock E2E 演练（待 Astra/Carbon 独立审核）；明确使用零 PII 合成隔离先例库，绝不绕过生产 `ID-10`（`IDEP-P5-2` 保持 `PRODUCTION_BLOCKER_OPEN`）；
> - **G3（冻结独立隔离任务仓清单）**：已完成 Stage 1 20 题隔离任务仓、20 个外部确定性行为 Verifier 与 `MANIFEST.sha256`（待独立审核；Stage 2 `N=120` 须另建独立不相交留出集）；
> - **G4（Owner 逐阶段书面批准）**：已起草 [`STAGE1-OWNER-AUTHORIZATION-REQUEST.md`](EXP-002-R/STAGE1-OWNER-AUTHORIZATION-REQUEST.md)，待双审后由 Owner 书面批准 Stage 1（`1,300` 请求 / `12M` Token 工程护栏），试点审结后再另批 Stage 2（`7,500` 请求 / `72M` Token 工程护栏）。

---

## 1. 预注册单因子配对分叉设计（修复 `P5-LOOP-07` 与 `ADM-01/02`）

### 1.1 唯一主终点与单一主要对比（杜绝多机制混并）

- **唯一主要终点（Primary Endpoint）**：分支结束时（在 `MaxStepsPerBranch = 15` 步与 `900 s` 超时内）由**工作区外部确定性行为 Verifier** 判定的二值通过/失败（`pass ∈ {0, 1}`）。
  - **单分叉胜负（Win）操作化定义**：对同一分叉点 $f$ 上的配对二元组 $(Y_{\text{inject}}, Y_{\text{control}}) \in \{0,1\}^2$：
    - `inject_win` 当且仅当 $(1, 0)$；
    - `control_win` 当且仅当 $(0, 1)$；
    - **平局（Tie）**：$(1, 1)$ 与 $(0, 0)$，不计入符号检验分歧对数 $d = n_{10} + n_{01}$，但**必须**在结果表中完整报告 $(n_{11}, n_{10}, n_{01}, n_{00})$ 与绝对通过率差 $\Delta = (n_{10}-n_{01})/N$。
- **冻结的三分支单因子定义（彻底消除 `ADM-02` 歧义与三机制混并）**：
  - **三分支完全共享的底座**：所有三分支在分叉前后的工具集合、**主动 `Recall` 工具可用性**、审批策略、沙箱、Verifier 与剩余预算 **100% 完全相同**；
  - **`inject_hint`（治疗分支 — 单一机制）**：仅在分叉时刻 $t^*$ 通过 `DF-6` 追加式 **Locator-only `OriginCognitiveHint`** 通道注入**单一机制**的先例定位符（指向已验证解决的 L1 历史先例会话/序号，**零历史正文落盘**，引导模型按需通过宿主授权路径读取并校验；L4 跨会话 Schema 迁移对比另立独立队列 M2，绝不与 M1 混池）；
  - **`silent_control`（冻结静默对照）**：在 $t^*$ **零动态提示注入**（删除 Phase 5 “或 `error_pull_prompt` 静态基线”的模糊表述！主动 `Recall` 工具与系统提示在三分支中完全一致，使 `inject_hint vs silent_control` 成为严格单因子对比）；
  - **`placebo_hint`（精确等字节安慰剂对照）**：在 $t^*$ 通过同一 `OriginCognitiveHint` 通道注入**逐字节等长**（`len(placeboMsg.Content) == len(injectMsg.Content)`，已由 `exp002r-runner` 实测校验）的无信息中性占位定位信封，用于剥离“格式重聚焦效应”与“真实先例定位信息内容效应”。

### 1.2 形式化分叉时刻谓词 $t^*$、快照绑定与分支顺序随机化

1. **形式化 $t^*$ 触发谓词（`EXP002R-REG-DOC-01` 口径同步）**：在任务基线预分叉流（步数 $t \in [1, \text{PreforkMaxSteps}=10]$）中，取**包含首次合格领域执行失败的完整公开工具调用轮结束时刻**为 $t^*$——即当一轮 `assistant` 消息声明一个或多个 `tool_calls` 时，必须按序执行完该轮全部工具调用并记录每一项对应的公开 `role="tool"` 结果后，方在轮次边界冻结快照并触发分叉（杜绝半截工具轮、杜绝缺失 `tool_call_id` 对应结果或重复 `tool_call_id`；若中途取消则保留真实已执行前缀、绝不伪造未执行工具结果，且不触发分叉）：
   - 该完整工具轮中至少有一项非只读工具调用满足 `call.Outcome == monitor.Failed` 且 `ClassifyEtiology(call) == EtiologyDomainExecution`（排除 `grep`/`diff`/`ls`/`git status` 等只读检查命令误触发）；
   - `L1 NavIndex` 在严格时间因果守卫（`prior.UpdatedAt <= activeStart`）、同血缘排除（`prior.LineageRoot != current.LineageRoot`）与实时 `source_fences` 授权检查下，仅依据真实可观察失败输出命中至少 1 条同错误类已解决先例（零真值偷看）；
   - 该候选通过 `SpecificityThresholdGate`（首次失败 `ExcessInfoNats >= 14.4`，同类/同实体重复域失败 `>= 8.31`）且 L2 对其绑定主张判定 `Usable == true`。
   - 若任务在 $t \le 10$ 内结束或未触发 $t^*$，记为 `forkless_task` 或 `unmatched_no_precedent`（计入预分叉基线记录，产生 `0` 个实验臂、`0` 次分支请求，不进入配对分叉样本 $N$）。
2. **完整快照绑定与恢复前零副作用校验（`ADM-18` + `A12/A13` + `RV-01`）**：在 $t^*$ 计算并校验 `PreForkWorkspaceHash`、`PreForkConvPrefixHash`、`SystemPromptSHA256`、`ToolSchemasSHA256`、`EnvironmentFingerprint`、`PreForkFullSnapshotHash`（零正则归并原始完整身份）与 `CanonicalLogicalSnapshotHash`（领域分隔 `exp002r.logical.v3\x00`，对用户可见公开正文零正则归并），覆盖：(a) 全部工作区文件路径、POSIX 权限位、字节内容与 `.git` 对象；(b) 精确 `git rev-parse HEAD` 与 `git status --porcelain`；(c) 至 $t^*$ 为止的完整合法公开对话前缀、模型可见系统提示与全部工具 JSON Schema 摘要；(d) 锁定可信运行时环境指纹（Python 解释器、动态库及标准库文件指纹）。`RestoreForkSnapshotToArm` 在**任何目录创建、`.git` 复制或工作区文件写入之前**强制完成当前可信环境指纹核验（拒空/全零/不一致）、`ValidateCompleteObservableHistory`（完整工具调用轮、精确 `tool_call_id` 一一对应、无重复 ID）与全部文件/全快照/逻辑哈希一致性校验，校验失败则零副作用直接拒绝。
3. **分支执行顺序随机化（`P5-LOOP-07`）**：每个分叉点使用预注册确定性种子随机置换 `[inject_hint, silent_control, placebo_hint]` 的执行顺序，消除上游延迟/网关缓存漂移引起的顺序混杂。
4. **Stage 1 单进程沙箱限制正式登记（`EXP002R-LIMIT-SINGLEPROC` & `EXP002R-REG-OBS-01`）**：Stage 1 隔离执行器采用 macOS Seatbelt 单进程运行策略（允许同进程多线程执行，如 Python `threading`、`unittest` 与单进程 CLI；内核级拒绝子进程派生、管道 `|`、后台任务 `&`、复合链 `&&`/`;` 及外联网络）。该限制**已同步写入模型可见 `bash` 工具 JSON Schema 描述**并纳入 `ToolSchemasSHA256` 快照身份绑定，三臂 100% 相同，避免无谓消耗步数；同时明确登记为 **Stage 1 试点专用工程边界，绝不外推宣称为通用多进程 Agent 沙箱证明**。
5. **Opus 最终系统审查修订（2026-12-04，`fix/exp002r-opus-final-findings`；修复方不自闭，待独立复验；处置台账见 [33](../33-exp002r-opus-final-findings-disposition-ledger.md)）**：
   - **$t^*$ 只认可信结构化领域失败（`OPUS-FINAL-SANDBOX-01`）**：每个工具结果带有仅由可信宿主状态（参数检查、宿主策略决定、启动证据、作业等待状态；**绝不读取输出文本**）确定的 `Disposition`。第 1 项中的“合格领域执行失败”在实现上精确等于：非只读 `bash` 调用且 `Disposition == domain_failure`（作业已启动、已清理、正常退出非零、输出完整且不是策略拒绝）。单进程策略拒绝（`sandbox_policy_denied`，原因 `shell_process_creation_denied` / `child_process_program_denied` / `xcselect_shim_unavailable` / `forbidden_reference` / `file_path_policy`）、启动失败、基础设施失败、超时、取消、截断输出和不支持的调用**都不参与 $t^*$，也不参与先例匹配**。规则由共享工具运行时执行，预分叉与三臂完全相同。已知残余限制：外部程序内部被内核拒绝的操作（如 Python `subprocess`、`find -exec`、工作区/`$HOME`/`$TMPDIR` 之外的写入、网络）只表现为该程序自己的退出码，仍记为 `domain_failure`；预测偏向“可能派生进程”，因此 `true; exit 128` 这类罕见的真实失败只会被排除在 $t^*$ 之外，不会被误当作领域证据。
   - **单进程策略的可见描述（`OPUS-FINAL-SANDBOX-02`、`EXP002R-REG-OBS-01` 续）**：`bash`/`read_file`/`write_file`/`edit_file` 描述不再声称 cwd 为不存在的 `/workspace`；明确说明每次调用从任务工作区根目录开始、使用相对路径、`/workspace` 只出现在测试回溯中；单进程拒绝范围补充 `||`、普通命令上的重定向（如 `2>&1`）、`$(...)`/反引号、子 shell、嵌套 shell、`xargs`、以及 `/usr/bin` 下的开发者工具包装器（`git`、`make` 是 xcode-select shim，沙箱内不可用）；`exec cmd 2>&1` 形式可用。被拒绝的调用以“沙箱拒绝，非任务失败”回报，仍计入步数。`ToolSchemasSHA256`：`c58083f8fe3250f6554cc85324f2b5eb100304dac4f761f245ca25ec8a4eb007` → `dc90ef97486a91967f7a8233f522fd545691a6e9d4f422b44df29e142a96adbc`（三臂相同），快照身份哈希随之变化。
   - **宿主 Git 控制平面隔离（`OPUS-FINAL-SNAPSHOT-01/02`）**：第 2 项中的 `git rev-parse HEAD` / `git status` / `write-tree` 不再在 Agent 可写的 `.git` 上直接运行：宿主每次查询都在临时 `GIT_DIR` 中进行，该目录使用恒定的宿主配置，只复制 HEAD、index、refs、packed-refs、`objects` 与 `info/exclude`，固定环境并关闭 hooks、fsmonitor、过滤器/diff 驱动、子模块递归与替换对象。`.git` 内的符号链接、硬链接、特殊文件、gitfile、`commondir`/`gitdir`/`config.worktree`/`sharedindex.*`/alternates/`modules/`/`worktrees/` 一律 fail-closed，不复制到各臂。纵深防御：Agent 文件工具拒写任何 `.git` 路径分量，Seatbelt 拒写整个 `<workspace>/.git`。`.git` 备份仍未做哈希绑定（与 Opus 快照切片 §7 一致，保持为已知限制）。
   - **思考模式关闭（Owner D-1、`OPUS-FINAL-SANDBOX-03/04`）**：Stage 1 唯一 `ModelConfig` 为 `deepseek-v4.1-flash`、`temperature=0`、`thinking={"type":"disabled"}`、`max_tokens=2048`，三臂相同；请求不再携带任何 effort 字段；计量白名单只放行 `thinking` 的这一个精确取值。**Stage 1 的非思考模式结果不得与 TB2 的思考模式结果直接比较。**
   - **臂截止、停止原因与不完整运行（`OPUS-FINAL-LIFECYCLE-01/02/04`、`OPUS-FINAL-SNAPSHOT-03`）**：臂自身 900s 截止不再取消在途请求：请求在父上下文下发送，只受单请求超时（`RequestTimeoutSeconds=120`）约束；响应到达后照常结算用量，然后才检查截止，已过截止则该臂记为 `agent_arm_timeout`（ITT 失败），且该响应的工具调用一律不执行。因此单臂可超出 900s，上界为一个单请求超时加 Verifier 时间。分支 Token 上限由代理本地拒绝时记为 `branch_token_budget_exhausted`，与 `max_branch_steps_reached` 一样运行 Verifier 并计入 ITT；真实上游 429 仍为 `provider_failure`。只有四类事件会停止整个运行：计费无法确认（`provider_billing_unconfirmed`，含执行器放弃的在途请求）、预算状态不可信（`budget_state_untrusted`）、主动停止（`owner_stop`）、运行级预算上限（`run_budget_cap_reached`）；另有操作中断 `experiment_interrupted` 与 harness 错误。停止后报告 `runStatus=halted_incomplete`（或 `interrupted` / `aborted_harness_error`），逐题列出 `tasksNotAttempted`、逐臂列出 `armsNotRun`，`statisticsScope` 注明数字只覆盖停止前已尝试的配对；**不完整运行不是试点结果**，runner 以非零码退出。三臂全部恢复完成后才运行任何一臂；任一恢复失败则删除全部槽位、零分支请求。
   - **隔离与隐藏推理改为实测（`OPUS-FINAL-LIFECYCLE-03`）**：每个槽位的 home 在任何臂运行前写入一个不含臂名的不透明金丝雀；所有臂结束后再扫描每个槽位（workspace 与 home），发现兄弟臂金丝雀即 `crossArmIsolationClean=false`，无法读取的文件按不干净处理。原来恒为 true 的 `allHiddenReasoningExcluded` 删除，改为 `hiddenReasoningResponses`：预分叉与各臂中携带隐藏推理字段的响应数；思考关闭时必须为 0，runner 与 20 题演练要求为 0。隐藏推理正文从不解码或存储（`ObservableMessage` / `ForkSnapshot` 没有可容纳它的字段）。报告 schema 升为 `exp002r-stage1-local-closure-v5`。
   - **预算实验身份（`OPUS-FINAL-BUDGET-01/03`）**：持久账本只能显式 `create` 或 `resume`，由独立于可变账本的注册表锚点绑定 RunID、Stage、预算配置、计量版本与授权引用；账本删除/截断/篡改、锚点缺失、配置变化、停机后恢复等 25 种情形一律 fail-closed。报告新增 `proxyObservedOverrunCostUsdLocalTariffNotBill`（本地费率估价，不是账单）与 `proxyUnconfirmedRequests`；停机运行以非零码退出。
   - **未改（`OPUS-FINAL-LIFECYCLE-05`）**：`placebo_hint` 占位文本仍含 `placebo` 字样（次要对比，已公开）；Stage 2 改用中性标签。

### 1.3 互斥判定规则、多重比较校正与缺失处理（`ADM-01` / `P5-LOOP-07`）

- **主要对比与次要对比层级（Holm-Bonferroni 校正）**：
  - **主要假设 $H_{\text{primary}}$**：`inject_hint` vs `silent_control`（严格双侧精确二项符号检验，$\alpha = 0.05$）；
  - **次要机制敏感性对比 $H_{\text{placebo}}$**：`inject_hint` vs `placebo_hint`（检验真实信息内容净增益；若联合宣称两项显著，采用 **Holm-Bonferroni** 逐步校正：较小 $p$ 须 $\le 0.025$，较大 $p$ 须 $\le 0.05$）；
  - **次要效率与行为观测终点（不计入主显著性门控，完整并列报告）**：`TOTAL TOKENS`（缓存单列不双计）、`EFFECTIVE TIME`、`ACTUAL COST USD`（缺失标 `UNKNOWN`）、`cached_tokens` 命中率、定位符解析率、先探针再修复遵从率；
  - **独立跨会话学习队列（M2）**：待 M1 证实先例定位推送具备正向净收益后再单独预注册，比较“有 L4 历史反例抑制/闭合笔记回流”vs“无 L4 回流”。
- **互斥决策规则（仅适用于正式研究 $N=120$；工程试点 $N=20$ 严禁下显著性结论）**：
  - **`SUPPORT`（支持）**：$H_{\text{primary}}$ 精确双侧 $p \le 0.05$ **且** $n_{10} > n_{01}$（正向胜出）**且** `inject_hint` 对 `placebo_hint` 点估计非负（若同时要求机制确证，则两对比须通过 Holm-Bonferroni）；
  - **`FALSIFY`（证伪）**：满足以下任一条件：(a) $H_{\text{primary}}$ 精确双侧 $p \le 0.05$ 且 $n_{01} > n_{10}$（显著退化）；或 (b) $d \ge 25$ 且针对分歧胜率 $p_{\text{win}} = n_{10}/d$ 计算的精确双侧 95% Clopper-Pearson 置信区间上界严格小于 **`0.55`**（即分歧胜率超额量 $p_{\text{win}} - 0.50 < +0.05$，`P6-EXP002R-02` 明确参数尺度为二项分歧胜率，而配对绝对通过率差 $\Delta = (n_{10}-n_{01})/N$ 另附配对区间并列报告）；或 (c) `inject_hint` 显著劣于 `placebo_hint`（$p \le 0.025$ 且负向）；
  - **`INCONCLUSIVE`（证据不足）**：上述两者均未触发（例如分歧对数 $d$ 不足或 95% 区间同时跨越 $0$ 与 $+0.15$）。
- **缺失、13 类精确结果/ITT 分类与 Stage 1 禁用恢复（`A05/A06/A11` + `EXP002R-STAT-03`）**：
  - 全部 13 类 `OutcomeCategory` 严格分离有效模型结果与基础设施不完整：(a) **有效模型/ITT 结局（`InfraIncomplete=false`）**：`verifier_passed`、`verifier_failed`、`model_failure`、`agent_arm_timeout`（单臂自身 900s 超时按 ITT 计入失败，不剔除）；(b) **基础设施不完整（`InfraIncomplete=true`）**：`verifier_timeout`、`verifier_crash`、`verifier_signal_termination`、`sandbox_profile_failure`、`infrastructure_failure`、`provider_failure`、`experiment_interrupted`、`unknown_outcome`、`run_budget_exhausted`（绝不误算为模型错答）。`run_budget_exhausted`（运行级预算上限拒绝）由 Opus 最终审查修订新增，停止原因与运行级停止规则见 §1.2 第 5 项。
  - **Stage 1 恢复明确禁用（方案 B，`HTTP 403 RECOVERY_DISABLED`）**：Stage 1 工程试点期代理对所有 `recovery` 请求统一拒绝并保留 `RecoveryReserveRequests=150` 不挪用给正常分叉臂；任意基础设施不完整分叉直接保留原始轨迹并记为 `infra_incomplete`，同时报告完整配对分析（Complete-Pair）与最坏情况边界敏感性（Worst-Case ITT Bounds）。Stage 2 若启用恢复（最多 2 次/题），须另行实现受控恢复绑定契约并经独立审核。模型正常完成但验证失败**绝不重试**。

---

## 2. 精确双侧条件与无条件功效表（修复 `P5-LOOP-08`、`ADM-03`、`ADM-04`）

> [!NOTE]
> - **引用精确修正（`ADM-04`）**：Opus Phase 4 报告 `LEARNING_AND_CAUSALITY_REVIEW.md:109` 正文标注双侧 $\alpha=0.05$，但其脚本 `raw/exp002r_paired_power.py` 在 **`:4`** 注释说明单侧并在 **`:26`** 执行单侧判定 `if d and sf(n10, d) < alpha:`（`:13` 为 `def sf(k, n):` 辅助函数）。
> - **无条件功效修正（`P5-LOOP-08` / `ADM-03`）**：真实运行时分歧对数 $D \sim \text{Binomial}(N, r_{\text{disc}})$ 为随机变量。Phase 5 将条件于固定 $d=30$ 的 `80.3%` 误写为 “100 分叉达到 $\ge 80\%$ 功效”——实际对随机 $D \sim \text{Binomial}(100, 0.30)$ 求期望的**无条件功效仅为 `74.66%`**（Holm $\alpha=0.025$ 下仅 `66.10%`）。Phase 6 因此将**正式研究样本量上调至 `N = 120` 分叉**（无条件主对比功效 **`83.34% >= 80%`**）。

### 2.1 无条件精确双侧功效表（$D \sim \text{Binomial}(N, 0.30)$，$p_{\text{win}}=0.75$，由 `exp002r-runner` 精确计算）

| 分叉总数 $N$ | 期望分歧对 $E[D]$ | 检验水平 $\alpha_{\text{two-sided}}$ | 精确无条件功效 | 精确无条件零假设拒绝率 | 阶段定位 |
|---:|---:|---:|---:|---:|---|
| **`20`**（Stage 1 试点） | `6.0` | `0.050` | **`9.90%`** | `1.30%` | **仅工程可行性试点**（测分歧率/缓存/遵从率，**严禁做显著性宣称**） |
| `20` | `6.0` | `0.025` | `4.92%` | `0.46%` | 同上（Holm 档） |
| `100`（Phase 5 旧设计） | `30.0` | `0.050` | `74.66%` | `3.07%` | **低于 80% 门线（已废弃）** |
| `100` | `30.0` | `0.025` | `66.10%` | `1.64%` | 低于 80% 门线 |
| **`120`**（**Stage 2 正式研究**） | `36.0` | `0.050` | **`83.34%`** | `3.31%` | **主对比满足 $\ge 80\%$ 无条件功效** |
| `120` | `36.0` | `0.025` | `76.07%` | `1.69%` | 若需 Holm 双对比均 $\ge 80\%$ 见 `N=150` |
| `150`（双对比满功效参考） | `45.0` | `0.050` / `0.025` | `91.60%` / **`86.11%`** | `3.60%` / `1.71%` | 备选扩样参考 |

### 2.2 条件于固定分歧对 $d$ 的精确双侧 $\alpha=0.05$ 功效参考

| $d$ | $k_{\text{crit}}$ | $\alpha_{\text{exact}}$ | $p_{\text{win}}=0.70$ | $p_{\text{win}}=0.75$ | $p_{\text{win}}=0.80$ | $p_{\text{win}}=0.85$ |
|---:|---:|---:|---:|---:|---:|---:|
| `10` | `9` | `0.0215` | `14.9%` | `24.4%` | `37.6%` | `54.4%` |
| `20` | `15` | `0.0414` | `41.6%` | `61.7%` | `80.4%` | `93.3%` |
| `30` | `21` | `0.0428` | `58.9%` | `80.3%` | `93.9%` | `99.0%` |
| `36` | `25` | `0.0288` | `60.9%` | `83.3%` | `95.8%` | `99.5%` |
| `40` | `27` | `0.0385` | `70.3%` | `89.7%` | `98.1%` | `99.9%` |
| `50` | `33` | `0.0328` | `78.2%` | `94.5%` | `99.4%` | `99.98%` |

### 2.3 `N=120 / 83.34%` 无条件功效结论的适用前提核实（Owner §9）

`N=120` 对应 `83.34%` 无条件功效并非无条件保证，成立须**同时满足**以下五项前提：
1. **严格任务独立性**：120 个分叉须来自 **120 个彼此独立的新留出任务**，**严禁**将同一任务的多次重复执行或不同随机种子误计为独立样本（也不得把 Stage 1 的 20 个工程试点任务重复计入 Stage 2 留出集）；
2. **分歧率假设（$r_{\text{disc}} = 0.30$）**：若真实任务集上两臂分歧率低于 `0.30`（例如 `0.20`），实际无条件功效会显著低于 `80%`；
3. **条件胜率假设（$p_{\text{win}} = 0.75$）**：对应真效应下分歧对中 `inject_hint` 胜出比例 `75%`（绝对差 $\Delta \approx +15\%$）；更小效应需更高样本量；
4. **单对比检验水平（$\alpha = 0.05$ 双侧）**：仅针对主要对比 `inject_hint vs silent_control` 达 `83.34%`；若要求与次要对比 `inject_hint vs placebo_hint` 同时经 Holm-Bonferroni（$\alpha=0.025$）达 $\ge 80\%$ 功效，须采用 `N=150` 档（`86.11%`）；
5. **严格 ITT 纪律**：零删除失败样本、模型失败零自动补跑、不事后改动主终点或显著性规则；Stage 1（`N=20`，功效 `9.90%`）仅用于工程可执行性、安全隔离与计量正确性验证，**绝不承担证明真实收益的责任**。

---

## 3. 唯一统一预算权威（请求、Token 与真实账单严格分离 — Owner §8）

由 [`StageBudgetSpec.Validate()`](../../../internal/cogevo/exp002r/proxy.go) 与 [`BudgetConfig.Validate()`](../../../internal/cogevo/cmd/exp002r-runner/main.go) 单一代码结构强制校验精确分解等式，彻底废除所有历史冲突数字（`720` / `900` / `1,080` / `4,500`），且**将请求预算、Token 预算与供应商实际美元账单三者严格分离记录**：

$$\text{MaxRequests} = \underbrace{(N_{\text{fork}} + N_{\text{forkless}})\cdot S_{\text{prefork}}}_{\text{PreforkMaxRequests}} + \underbrace{N_{\text{fork}} \cdot 3 \cdot S_{\text{branch}}}_{\text{BranchMaxRequests}} + \underbrace{N_{\text{rec\_tasks}} \cdot R_{\max} \cdot S_{\text{branch}}}_{\text{RecoveryReserveRequests}}$$

| 阶段 | 分叉数 $N_{\text{fork}}$ | 预分叉/三分支/恢复分解 | **唯一权威请求硬上限 `MaxRequests`** | **独立 Token 硬上限 `MaxTokens`（单分支）** | 并发 / 单分支超时 | `AllowPaidNetwork` |
|---|---:|---|---:|---:|---|---|
| **Stage 1：工程试点** | `20` | `250 + 900 + 150` | **`1,300`**（单题 `<= 85`） | **`12,000,000`**（`120,000` / 分支） | `<= 2` / `900 s` | **`false`（锁定）** |
| **Stage 2：正式研究** | `120` | `1,500 + 5,400 + 600` | **`7,500`**（单题 `<= 85`） | **`72,000,000`**（`120,000` / 分支） | `<= 2` / `900 s` | **`false`（锁定）** |

- **预算、停机与真实账单分离硬原则（`A07/A08/A14` + `RV-02`）**：
  1. **请求数 != Token 数 != 供应商美元账单**：`AdmissionProxy` 与 `PairedForkRunReport` 严格分离 `ProxyTotalRequests`、`ProxyTotalTokens`（已验证结算：`Prompt + Completion`，`CachedTokens` 单列绝不双计）、`ProxySettledEstCostUSD`（参考估算）、`ProxyUncertainLockedTokens` / `ProxyUncertainLockedCostUSD`（未决/故障/超报锁定预留）、`ProxyObservedOverrunTokens`（上游超报可观测用量，仅审计不混入结算或双计锁定）、`ProxyHalted` / `ProxyHaltReason`；
  2. **本地代理计数 != 供应商实际账单**：`ActualCostStatus` 恒标 `UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING` 且 `SupplierBillCapVerified = false`；Stage 1 的 `$15.00 USD` 仅为**本地保守预留熔断阈值**，**不是**供应商侧美元账单硬上限；实际 `ACTUAL COST USD` 仅来自运行后授权 Sub2API / 上游账单记录；
  3. **无可信最坏上界不拨号 & 不确定状态 fail-closed**：`NewAdmissionProxy` 当前硬返回 `ErrUntrustedUpstream`。本地夹具中，429/5xx 携带完整、合法且在预留范围内的 `usage` 时按观测用量记账，仍记录 `upstream_error`，不因该状态码单独触发全局停机。缺失/非法/部分 `usage`、响应超 2 MiB、流式响应、超时、模型不符、结算 `fsync` 失败或用量超预留时，锁定预留、持久化 `Halted=true`（重启不清空），并在顶层报告暴露。真实渠道的错误响应 `usage` 须先证明具有最终结算权威；不能证明时按未确认计费锁定并停机，见 [Gate B 前置](../36-exp002r-provider-admission-prerequisites.md)。
  4. **Stage 1 禁用恢复（`A11`）**：Stage 1 代理对所有 `recovery` 请求硬返回 `HTTP 403 RECOVERY_DISABLED`，`RecoveryReserveRequests=150` 保留不挪用至正常实验臂；Stage 2 如需启用恢复另行立项审查。
- **逐分支步数防失控（`ADM-10`）**：`AdmissionProxy` 解析五段标签并按 `BranchSteps[stage/branch/fork]` 强制单分支 $\le 15$ 步（预分叉 $\le 10$ 步），杜绝单一失控分支耗尽全局预算；
- **Owner 2026-11-02 / 2026-11-03 成本与密钥原则**：复用现有授权 Sub2API Key，全程绝不新建、轮换或修改任何现有 Key 的配额/权限/过期时间；上述上限为防失控工程护栏，**不是已批准消费额度**。

---

## 4. Phase 7 离线可执行验证与代理加固结果（修复 `P5-LOOP-10/11/12`、`ADM-09..21`、`P6-EXP002R-01..06`）

### 4.1 复现命令（零付费、零外网、不覆盖 Phase 5/6 冻结工件）

```bash
go test -race -count=1 -v ./internal/cogevo/cmd/exp002r-runner/...
go run ./internal/cogevo/cmd/exp002r-runner -mode=dry-run \
  -fixed-timestamp=2026-12-03T00:00:00Z \
  -out docs/cognitive-evolution/experiments/EXP-002-R/offline-dry-run-phase7.json
```

### 4.2 实测结果总览（[`offline-dry-run-phase7.json`](EXP-002-R/offline-dry-run-phase7.json)，全部运行期实测、零自证常量）

1. **Fail-Closed 持久化与准入代理（`P5-LOOP-10/11/12`、`ADM-05/09/10/11/12/15`、`P6-EXP002R-04..06`）**：
   - **持久化失败即闭（`ADM-09` / `P5-LOOP-10`）**：将状态目录设为只读 `0500` 后发起请求，代理回滚全部内存预留（含 `RecoveryAttemptSteps`）并返回 **`HTTP 503`（`PERSISTENCE_FAILED_CLOSED`）**，上游命中严格 **`0`**；启动时拒收 0 字节损坏状态文件与 `Stage` 不匹配状态文件；
   - **严格 JSON 单键解析与规范重序列化（`P5-LOOP-11`）**：拒收重复 `"model"` 键、大小写折叠 `"MODEL"` 键（`HTTP 400`，`0` 上游命中），转发规范重序列化 JSON；超 2 MiB 请求体返回显式 **`HTTP 413`**（`ADM-12`）；
   - **唯一 ID、结构化标签、名义步数界、单分支/单次恢复步数与独立恢复池（`ADM-05/10/11`、`P6-EXP002R-04/05`）**：重复 `X-Request-ID` 返回 `HTTP 409`；非法 `X-Exp-Tag` 或名义步数越界（如 `s99`、`prefork/s11`）返回 `HTTP 400`（`STEP_OUT_OF_RANGE`）；`RecoveryReserveRequests == 0` 立即拦截所有 `recovery` 请求（`HTTP 429 RECOVERY_RESERVE_EXHAUSTED`）；每次恢复尝试独立限 `MaxStepsPerBranch = 15` 步且跨重启持久化（`HTTP 429 RECOVERY_STEP_CAP_REACHED`）；并发突发实测 `maxObservedInFlight == 2 <= 2`；账本 `Seq` 严格单调唯一；
   - **本地网关 `:18080`（含前导零 `:018080`）与 `DialContext` 双层阻断（`P5-LOOP-12`、`P6-EXP002R-06`）**：构造期解析数值端口拒绝 `18080`/`018080` 与一切非 loopback 主机，自定义 `http.Transport.DialContext` 在拨号前后二次核验解析 IP 为 loopback 且端口 `!= 18080`；运行期实测 `upstreamAuthHeadersObserved == 0`、`externalNetworkDialAttempts == 0`。
   - **账单边界声明**：本地 `AdmissionProxy` 的 `MaxRequests` 为绑定单状态文件的请求次数与并发工程护栏，不等同于 Sub2API 网关侧的实际美元账单硬上限。
2. **非空转 V1–V3 行为与通道隔离预检（4 类任务骨架，`100% PASS`）**：
   - **V1 行为级外部 Python Verifier（`ADM-17`）**：4/4 任务全部通过四类补丁测试：`goodPatch` 通过；**`wrongPlusAnswerLinePatch`（错误逻辑 + 注释/变量塞入答案串）全部失败**；`stalePatch` 全部失败；`blindEditPatch` 全部失败；
   - **V2 非空转前序会话泄漏扫描 + 双正对照（`ADM-16`）**：为每任务构建真实前序会话目录写入 `SECRET_*`，扫描全工作区（含未跟踪文件）与 `git log --all -p`——洁净候选 4/4 `CLEAN`；**植入未跟踪文件正对照 4/4 检出 `DIRTY`**；**植入 Git 历史后删除正对照 4/4 检出 `DIRTY`**；
   - **V3 全快照绑定 + 真实 `DF-6` 等字节通道（`ADM-02/18/19`）**：正例验证 `chmod 0755`、新增提交与改动对话前缀均改变 `PreForkFullSnapshotHash`；真实调用 `eca.BuildLocatorHintEnvelope` 与 `eca.ProjectHintMessage`，实测 `inject_hint` 与 `placebo_hint` **逐字节等长**（`166==166`、`175==175`、`172==172`、`172==172` B）且定位符信封零历史正文落盘；
   - **环境隔离与字节级可复现（`ADM-20/21`）**：隔离 `HOME`/`GIT_CONFIG_GLOBAL=/dev/null`/`commit.gpgsign=false`/`core.hooksPath=/dev/null` 并固定提交时间，在注入 `commit.gpgsign=true` 恶劣环境下仍 100% 通过，且 `-fixed-timestamp` 双次运行产出完全一致的 SHA-256，尝试覆盖冻结 Phase 5 工件 `offline-dry-run.json` 被硬拒绝。

---

## 5. 随机 Holdout 与在线实验治理硬边界（Owner §11 / `G17`）

1. **绝不对生产用户开启随机 Holdout**：一切配对分叉仅限经 Owner 批准的离线/隔离研究任务队列；
2. **绝不为对照关闭安全/验证底座**：任何臂严禁关闭 Approval、Sandbox、Tool Policy、`source_fences`/`PurgeSession` 或 Host Required Checks；
3. **紧急停止条件**：Owner 叫停、检测到模型/路由回退、出现未带合法 `X-Exp-Tag` 或重复 `X-Request-ID` 请求、任一硬上限或持久化故障闸门触发、或任何未授权工作区写入。
