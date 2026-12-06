# 14 — Core 2.0 integration: dependencies and conflicts

- **Status:** PROPOSED. Date 2026-12-01, revised 2026-12-02 (HOOK-PROBE, ID-09, HP-P1C overlap, EXP-008 result for ID-05). Baseline Core `main` `d0e631d`; Core 2.0 Host Platform per ADR-0026 (Accepted 2026-12-01; HP-P0/HP-P1 authorized, HP-P2..P5 not) on `feat/core-host-contract-v1` (`e1b169e` at first writing, `36ed3da` after HP-P1C, `1ef291d` at the last merge check on 2026-12-02) and the design package `wt/core-host-platform-design/docs/reports/host-platform-20261201/`.
- **Rule:** research code stays under `internal/cogevo/` and `docs/cognitive-evolution/` on `research/cognitive-evolution`. Nothing here is wired into a production path. Any production change to a shared authoritative module is raised as an Integration Dependency (ID) below and coordinated with the Core 2.0 owner before implementation.

## 1. Current overlap

| Parallel line | Files it changes (vs `main`) | Overlap with this branch |
|---|---|---|
| `feat/core-host-contract-v1` (HP-P1, HP-P1C) `1ef291d` | `hostapi/`, `host/`, `hostclient/`, `runtime/engine.go`, `runtime/supervisor.go`, `runtime/agent.go`, `runtime/checks.go`, `runtime/toolpolicy.go`, `runtime/workflow_approval.go` and other `runtime/` files, `internal/session/`, `internal/toolset/path.go`, `internal/lsp/`, `internal/mcp/`, `internal/repository/`, `cmd/lcx-go/`, `internal/agent/loop.go` (two run hooks `Prepare`, `BeforeFirstRequest`, 14 lines) | `internal/agent/loop.go`: both branches edit it, in different hunks (HP-P1C at the loop's start and first request; this branch at the post-hook Workflow observation, ID-09). See the merge check below |
| `feat/core-req-02-host-file-read` | `internal/toolset/host_read*.go`, `guard_test.go` | None |
| Host platform / desktop baseline design worktrees | `docs/reports/**` | None |

Outside `internal/cogevo/` and `docs/cognitive-evolution/`, this branch changes only the ID-09 fix (`internal/agent/loop.go`, `internal/agent/callback.go`) and adds its regression test (`runtime/hook_feedback_probe_test.go`). Everything else rebases on any Core 2.0 commit without conflict; ID-09 is not merged from here (§3).

**Merge check (2026-12-02).** `git merge-tree --write-tree feat/core-host-contract-v1 d07e6c9` (HP-P1C `36ed3da` with this branch through the ID-09 commit): no conflict, tree `64713a9`. On that tree: `go build ./...`, `go vet ./internal/agent ./runtime`, `go test ./internal/agent` and `go test -run TestHookFeedback ./runtime` pass. **Repeated** after HP-P1C moved to `1ef291d` (four commits in `host/`, `runtime/`, `internal/{lsp,mcp,repository,session}`, `cmd/lcx-go`; none in the ID-09 files): `git merge-tree --write-tree feat/core-host-contract-v1 research/cognitive-evolution` (this branch at `1ebae25`): no conflict, tree `55f0d6c`. On an export of that tree (`git archive`), the same four checks pass, and so does `go test ./internal/cogevo/...`. These are trial merges only; nothing was merged or pushed.

## 2. What the Stable Host Contract v1 says about cognition

`hostapi/methods.go` lists `cognitive.v1` as **unsupported ("not in Host API v1")**; `hostapi/events_v11.go` classifies `cognition.finalized`, `cognition.maintained` and `cognition.inheritance.failed` as optional events. ADR-0026 states that it does not change ADR-0023 or the Cognitive Core goals, and that unimplemented capabilities are reported, not faked.

Consequences for this program:

- Nothing proposed in [04](04-target-architecture.md) or [05](05-memory-architecture.md) requires a Host API change. The evidence lane is a model-facing tool change; the attention push runs inside Core.
- If Desktop later needs to show evidence hits or pushed items, that is an **additive** capability within major 1 (ADR-0026 §5), negotiated by handshake. It is not proposed now; the frozen v1 contract is not touched.
- The optional `cognition.*` events remain as they are; no new event is proposed.

## 3. Integration Dependencies

Ordered by when the roadmap ([15](15-implementation-roadmap.md)) would need them. ID-01..ID-08 are not requested; each becomes a request only after its experiment supports it and the Owner accepts the decision named. ID-09 is different: it fixes a defect that exists on `main` now, so it is offered for independent review and Core 2.0 coordination without waiting for any experiment.

| ID | Production change | Shared authority touched | Trigger (evidence needed first) | Coordination |
|---|---|---|---|---|
| **ID-01** Evidence lane in `recall` | New optional evidence section in the `recall` tool result (items with matched terms, plus the query terms that occur in no record, [05](05-memory-architecture.md) §5.4); tool description change | `internal/toolset/threads.go`, `runtime/threads.go` (Engine read path); model-facing tool schema; **Agent Loop provenance**: `resultSessions` (`internal/agent/provenance.go`) makes `recall` edges from `hits[].id` only, so the sessions of evidence items must be added there or a fence or revocation will not reach a reader that saw their text (found 2026-12-02) | EXP-006 done (storage measured, gate chosen on dev and falsified as a reliability signal on test, LD-10); decision D-01; EXP-002 approved and positive | Changes the static tool prefix once per release (one cache miss per session at upgrade). Lands on a new Core SHA; formal TB2 cohorts bind to their own SHA and are unaffected. Not a Host API change. The provenance change is a few lines in an existing switch case, but it is Agent Loop code |
| **ID-02** Evidence index storage | **(b) recommended** (D-02, revised after EXP-006): an in-process index built lazily per workspace, caught up at query time from newer rows (no migration, no write-path change). (a) derived postings tables in `lumencortex.db` via a new migration stays the measured alternative | (b) Engine memory budget; (a) production Migration, Session Store write path, `PurgeStep` derived-table list | EXP-006 §7.2: (b) 27 MB / 0.8 s on a tb2-size history, 507 MB / 31 s at 400 MB; (a) 3× text on disk, write p95 72 ms at 400 MB (H-ST-2 falsified); decision D-02 | (b) Must fit the HP-P3 Engine resource budget; above it the lane is off and says so. (a) Runtime owner is the single implementer of session migrations (Core 2.0 plan §5); serial integration; migration only after upgrade-check/backup gates (plan §7) |
| **ID-03** Per-unit time | Time per message for supersession and display | `session_messages` has no time column (`0001_v1.sql`) | **Not met** (2026-12-02): the EXP-006 cue rule helped only synthetic UPDATE queries and was nearly idle on real ones (LD-05) | Prefer a join to existing `journal` / `agent_steps` times (no schema change); a column is a migration under ID-02 rules |
| **ID-04** Privacy and fences for the derived index | Purge and fence changes must reach the index, including rows of other sessions that purge rewrites because they copy the deleted content (`internal/session/purge.go` `removeCopies`) | Privacy deletion contract, source fences | With ID-02 | (b) Drop the workspace's index on purge or fence change; no purge-list change. (a) Join the purge derived list **and** re-index rewritten rows; EXP-006 measured deletion only ([EXP-006](experiments/EXP-006-evidence-index-storage-and-abstention.md) §7.5) |
| **ID-05** Attention push | A trusted `runtime.LifecycleHook` on `AfterToolCall` returning bounded feedback, plus its push log | Agent Loop through **ID-09** (required before any session with a Workflow) and **ID-10** (required before a push copies any source text; a locator-only push does not need it); otherwise the existing hook seam ([04](04-target-architecture.md) §4.1); the Engine registers it. The first draft's "no Agent Loop change" is withdrawn ([HOOK-PROBE](experiments/HOOK-PROBE.md) §5) | EXP-008 **done** (2026-12-02, frozen corpus F1): cost holds on both corpora. Precision holds on omp, weakly (0.550), and is labeller-dependent on tb2, so the push arms go to EXP-002. Still needed: EXP-002 approved, with H-E2-3 supported for a push arm. Not yet designed: a limit on how often one precedent is pushed across sessions (EXP-008 D7). The repeated-failure monitor that shared this seam was rejected (EXP-003, decisions LD-09) | Registration point is host/Engine configuration. Must not be registered by default before D-04. Hook deadline 5 s, feedback ≤ 1,024 B are existing limits. The evidence index must drop pushed text from stored rows using the push log ([06](06-attention-architecture.md) §5.6) until ID-06 exists. Pushed text names each source id and is never built from a fenced source ([12](12-governance-and-safety.md) §3) |
| **ID-06** Structured notice (only if needed) | A distinct row origin or a structured field for pushed items | Agent Loop, Recovery Contract (ADR-0025), window projection | HOOK-PROBE H-HOOK-1: feedback is stored as plain text inside the tool row, so only a push log can separate it. Needed if the push log proves unreliable (for example, other hooks' feedback in the same row), or if EXP-002 shows `[hook]` text is not used or is confused with tool output | Highest-risk item; would need its own ADR. Not planned |
| **ID-07** Abstracted procedures | Changes to Experience records / validation | Cognition tables (`0014`–`0017` migrations), ADR-0023 | EXP-004 | Migration rules as ID-02(a); ADR-0023 amendment |
| **ID-08** Recorded support for notes (revised after EXP-005) | (a) A cite whose blob is computed without Git when `git` cannot run (`blob <len>\0content`, SHA-1; equal to `git hash-object` when no clean filter applies, conservative `stale` otherwise); (b) an observation cite kind `session#seq` checked against the stored row; (c) one read-time semantics for note cites, candidate sources and cognition dependencies (changed → `stale`, unverifiable → `unknown`). Event-driven marking, inferred (lexical) support and `touch` triggers are **not** requested: EXP-005 rejected them | `internal/repository/blobs.go` `FileBlobs`, `runtime/agent.go` `citeIn`, `taskstate.Cite`, ADR-0010 D1 amendment; Task State and claims for (c) | EXP-005 found the input gap (17 of 55 test note versions with an accepted cite; 83/170 dev and 39/72 test cite attempts refused, mostly for missing `git`). Becomes a request only if H-BIND-S or H-BR-1b (a model run) shows recorded support changes what the model does | Task State is in the Host contract's `TaskStateView`; notes there are additive and read-only through the host. (a) changes harness behaviour in images without Git, so it lands on a new Core SHA outside any frozen TB2 cohort. Current `main` already reports the missing-Git cause in the refusal (`citeIn`); the recorded runs predate that message |
| **ID-09** Workflow observes the tool result, not hook feedback | `observeWorkflow` receives the result before `appendHookFeedback`: one captured value in the top-level call path (`loop.go`) and in Experience application actions (`callback.go`) | Agent Loop | **None: a P2 correctness defect on `main` `d0e631d` today**, independent of cognition (HOOK-WF-1: an `AfterToolCall`/`AfterEval` feedback makes a JSON result unparseable, so a result condition never holds; HOOK-WF-2: a content condition can match the feedback's words, completing a workflow for a failed command). Reproduced, red/green in [HOOK-PROBE](experiments/HOOK-PROBE.md) | Fix and regression on this branch (`d07e6c9`); not merged from here. **Independent review PASS** (2026-12-02, reviewer that did not write it, `gpt-6.2-sol`; HOOK-PROBE §4). Needs a Core 2.0 owner decision on which line carries it. Rebases on HP-P1C's `loop.go` (different hunks). Both call paths (`loop.go`, `callback.go`) have a red/green regression |
| **ID-10** Hook feedback provenance | A hook result may name the sessions its feedback was derived from; the Agent Loop stores them as edges of the tool row, as `resultSessions` does for `recall` (`internal/agent/provenance.go` `sessionSourceEdges`), refusing a fenced source as edges already are | Agent Loop, provenance edges (Session Store schema unchanged) | HOOK-PROBE H-HOOK-4: a revocation reaches a reader that recalled a source but not one that was pushed the same text; deletion reaches the push only through the id in its text. Needed only if a push copies source text (EXP-002 would decide between locator-only and content pushes) | Small change in the loop's edge path; the hook API (`LifecycleResult`) gains one optional field, which is host-facing if hooks are host-configured (HP-P4/P5). Not requested |

## 4. Boundaries this program will not cross

- No second agent loop, no second permission or approval system, no separate memory database (all derived storage lives in the workspace's existing `lumencortex.db` or in memory).
- No change to the Stable Host Contract v1, Recovery Contract, Supervisor, Daemon or IPC design.
- No automatic registration of research hooks in Desktop or CLI; a research host registers them explicitly for an approved experiment.
- No memory or lesson can create or raise a Hard Policy; enforcement stays with Workflow, Approval, Sandbox and Tool Policy.
- No change to formal TB2 runners, datasets, keys or Docker settings.

## 5. Sequencing relative to Core 2.0 phases

| Core 2.0 phase | What cognition can do in parallel | What must wait |
|---|---|---|
| HP-P1 (now) | All offline research; EXP-003 (done), EXP-005/006/008/009 | Any change to `runtime/engine.go` (HP-P1 edits it) |
| HP-P2 daemon | ID-01 (read path, tool schema) can land independently | ID-02(a) migration until the daemon's upgrade/backup gates exist |
| HP-P3 resource budget | ID-02(b) sized against the Engine budget | — |
| HP-P4/P5 | ID-05 hook registration through host configuration | — |

## 6. Conflict risks to watch

1. **Engine read path.** `runtime/threads.go` is not changed by HP-P1, but `runtime/engine.go` is; ID-01 must rebase on the merged HP-P1 Engine.
2. **Tool prefix and caching.** Any tool-description change resets prompt caches once; batch ID-01 with other tool changes of the same release.
3. **TB2 comparability.** A Core SHA with ID-01 or ID-05 is a different harness. Benchmark cohorts bind to their SHA; cognitive changes must not land in the middle of a frozen cohort's candidate.
4. **Hook feedback contention.** Other hooks may also return `AfterToolCall` feedback; the 1,024-byte truncation applies to the joined feedback. ID-05 must measure its share.

---

## 7. Phase 4 ECA 集成依赖增补（ID-11..ID-14）与零冲突边界核验

Phase 4 全部新增代码与文档均严格限制在 `internal/cogevo/` 与 `docs/cognitive-evolution/` 内：
- **对共享生产模块修改数（相对 `ae33f58`）**：**`0` 个文件**（`git diff --stat ae33f58..HEAD -- ':!internal/cogevo' ':!docs/cognitive-evolution'` 为空）；
- **Core 2.0 最新主线无冲突验证（2026-12-02）**：在 `wt/cognitive-eca` 对最新 `feat/core-host-contract-v1`（`9ccc20075de0f07d472e2d250348a4cb66df616c`）执行 `git merge-tree --write-tree feat/core-host-contract-v1 HEAD`，结果**零冲突**（合成树 `f5e3edfa306d9197dc454c37c9de6bea46cfb1b2`）；
- **绝对不触碰边界**：零 Stable Host Contract v1 修改、零数据库迁移/Session Store schema 修改、零 Recovery Contract (ADR-0025) 修改、零权限/审批/Sandbox 模型修改、零生产路径接入。

若未来经过 `EXP-002-R` 在线因果验证及 Owner 明确批准后进入 Core 2.0 生产整合，新增以下四项协调依赖（与原有 `ID-01..ID-10` 保持兼容编号）：

| ID | 拟议生产变更（当前未实施） | 触及的共享权威模块 | 准入前提（必须先满足） | 与 Core 2.0 的协调要点 |
|---|---|---|---|---|
| **ID-11** `ReceiptNotes` 防护与原始工具行只读性 | 禁止任何认知 Hook 修改 `ToolResult.Content`；保持 `internal/agent/receipt_notes.go` 严格 JSON 解码不受污染，同时修正 `note_write` 拒绝路径不会意外触发前缀缓存雪崩 | `internal/agent/loop.go`, `internal/agent/receipt_notes.go` | `EXP-010` Part 4 已离线证明 `legacy_hook_append` 破坏 `ReceiptNotes`（200 轮成本 +3,911×）；随 `ID-12` 落地前，继续禁止内容推送进入生产 | 与 `ID-09` 互补：`ID-09` 修复 Workflow 观察点，`ID-11/12` 从根源消除工具行文本拼接污染 |
| **ID-12** 类型化 Locator-only 认知提示通道（Phase 6 修订） | 引入 Append-only **Locator-only `OriginCognitiveHint`** 通道（`immutable_typed_side_notice`，零历史正文落盘；正文仅在运行期经 `Store → Fence → derived_origins` 读取；Phase 4 `uncached_tail_typed_hint` 已降级为非默认实验对照，修复 `P5-MEM-16`），并在 L1 检索与上下文压缩器中跳过该 `Origin` | `internal/agent/loop.go`, `internal/agent/provenance.go`, `internal/session/purge.go`（`copyFilter`）, 请求窗口投影层（复用现有 `session_messages.origin` 列，**无需数据库迁移**） | 决策 `D-P5-4` + `IDEP-P5-2`（`ID-10` 生产接线与 `copyFilter` 闭环）+ `EXP-002-R` 证明定位符推送优于 `silent_control` | 取代旧 `ID-06` 与 Phase 4 尾槽默认表述；严格兼容 ADR-0025 Recovery，不改 Host API v1 |
| **ID-13** 读时有界 `RecheckDNF` 与正交隐私格求值 | 在读时依赖检查与记忆展示路径引入 `EvalBoundedDNFWithPrivacy`（$m\le 8, |C_k|\le 6$ + `ObsExists` 存在性校验 + 独立合取 `PrivacyWithheld` 传播）与 `ID-08(a)` 纯 Go Git Blob 哈希 | `internal/repository/blobs.go`, `internal/knowledge/`, 读时依赖求值路径（**无需迁移或写路径变更**） | 决策 `D-08` 获批 + `ID-08` 实施触发条件满足（`EXP-002-R` 验证带引注笔记确实改善任务表现） | 严格遵循 `G9`（隐私传播高于逻辑冗余）；读时计算，零持久化写入开销 |
| **ID-14** `DiagnosticRepairSchema` 投影复用 `Experience` | 在现有 `knowledge.ExperienceProposal` 与 `Assertion` 管线上支持对比片段提炼、只读消歧探针编排及反例 `AvoidWhen` 修订（**不建第二张学习表**） | `runtime/experience_execution.go`, `internal/knowledge/experience.go`（放宽探索含失败对比片段的只读提炼路径；保留高危操作 `RequiresHostGate`） | 决策 `D-10` 获批 + **`EXP-002-R` M2 跨会话在线实验**证明 Schema 迁移带来正向净收益且反例不退化 | 100% 复用现有 Experience 存储与 `SafeExperienceText` 校验（`EXP-010` Part 5 契约兼容率 100%）；高危动作仍完全交由 Host Approval / Workflow 裁决 |

---

## 8. Phase 5 收敛更新：`DF-1..DF-8` 集成边界、`ID-10` 生产阻断记录与 Core 缺陷独立移交（2026-12-02）

- **生产集成总状态**：**`BLOCKED`（零共享生产文件修改，严禁在双独立复验与 Owner 批准前合入生产）**。
- **范围纯洁性**：相对 `ae33f58`，Phase 5 全量改动严格限定于 `internal/cogevo/` 与 `docs/cognitive-evolution/`（`git diff --stat ae33f58..HEAD -- ':!internal/cogevo' ':!docs/cognitive-evolution'` 为空）。
- **Core 2.0 无冲突复核（2026-12-02）**：在最新 `feat/core-host-contract-v1`（`9ccc20075de0f07d472e2d250348a4cb66df616c`）与 Commit D (`3310121d`) 上执行 `git merge-tree --write-tree feat/core-host-contract-v1 HEAD`，零冲突（树 `bf3b53a288ba482147cdd4f65040f124811f3bd8`；冻结前 Commit F 将再复核最终树哈希）。

### 8.1 Phase 5 对 `ID-10`..`ID-14` 的精确修订

| 编号 | Phase 5 收敛状态 | 核心边界变更 |
|---|---|---|
| **`ID-10`（`PRODUCTION_BLOCKER_OPEN`）** | **显式保持阻断（Astra `CE-11`）** | 生产 Engine 最小暴露边界已收敛为四步（[`08-typed-cognitive-hint-channel.md`](08-typed-cognitive-hint-channel.md) §4）：在 `protocol.Message.Origin` 登记 `OriginCognitiveHint`、独立追加消息（不改 `ToolResult.Content`）、在 `internal/agent/provenance.go` 同事务写 `derived_origins` 并校验 `FenceEpoch`、投影层对已围栏源替换为 `WithdrawnHintPlaceholder`。原型 `EngineID10Wired` 恒为 `false`。 |
| **`ID-12`（修订为 `DF-6` 追加式默认）** | `CANDIDATE`（生产阻断） | 默认方案由 `uncached_tail_typed_hint` 切换为 **`immutable_typed_side_notice`**（0 缓存失效、全程 Compaction/Recovery 可审计、零 Provider 尾槽断点假设）；尾槽 TTL 降级为实验对照臂。 |
| **`ID-13`（升级为 P0 MVCC 快照 + `DF-2` Well-Founded LFP）** | `CANDIDATE`（生产阻断） | 生产接入强制经 `SnapshotWorld.AcquireSnapshot`（SQLite WAL 只读事务读取 `source_fences` 与 `derived_origins`）+ 暴露前 `ValidateExposure` 复检，禁止裸 `EpistemicWorld` 直连生产；`GitBlobSHA1` 明确限定为 `--no-filters` SHA-1 离线回退，不替代 `internal/repository.FileBlobs`（`URC-21`）。 |
| **`ID-15`（新增，对应 `DF-5`）** | `CANDIDATE`（生产阻断） | 软完成接地直接消费 Core 既有 `internal/taskstate.State.ClaimCoverage(currentFingerprint)` 与 `VerificationRecord`（`AssessCompletionGroundingFromCore`，`BlocksCompletion=false`），绝不在 Core 中引入第二套正则完成状态机。 |
| **Core 既有缺陷独立移交（`COG-EXPERIENCE-STEP-DEADLOCK`）** | **已独立归档，不在本分支修改生产代码** | `MaxExperienceSteps=16` 与 `apply_experience <= 8` 及 `matchExperienceActions` 精确 `ArgsDigest` 冲突的完整生产调用链、修复选项 A1/A2 与红绿测试规范见 [`19-core-defect-cog-experience-step-deadlock.md`](19-core-defect-cog-experience-step-deadlock.md)。 |

---

## 9. Phase 6 收敛更新：集成依赖台账（`IDEP-P5-1..6`）与双 Core 2.0 分支兼容性核验（2026-12-03）

- **生产集成总状态**：**`BLOCKED`（相对 `ae33f58` 零共享 Core 生产文件改动；全部生产依赖登记于下表，由 Core 2.0 主线统筹排期）**。
- **双分支 `git merge-tree` 实测（2026-12-03，修复 Astra `CORE20_COMPATIBILITY.md` 单分支遗漏）**：
  1. 对 **`feat/core-host-contract-v1`**（`9ccc2007`）：`git merge-tree --write-tree feat/core-host-contract-v1 HEAD` → **零冲突**（合成树 `fd6898101831829d2d9dae7ccad11ca2dac7064b`，最终冻结提交后再复验一次）；
  2. 对 **`feat/core-2.0-final-completion`**（`7240e8ee`）：`git merge-tree --write-tree feat/core-2.0-final-completion HEAD` → 仅在 `ae33f58` 之前继承的 3 个 `ID-09` 历史文件存在冲突（`internal/agent/callback.go`、`internal/agent/loop.go`、`runtime/hook_feedback_probe_test.go`），`internal/cogevo/` 与 `docs/cognitive-evolution/` **零冲突**。**明确集成解决路径（`IDEP-P5-6`）**：合入 Core 2.0 时对该 3 个文件一律**取 `feat/core-2.0-final-completion` 侧版本**（Core 2.0 已自带完整 `ID-09` 演进），绝不覆盖 Core 2.0 的 `agent`/`runtime` 代码。

### 9.1 Phase 6 / Phase 7 Core 2.0 集成依赖总表（`IDEP-P5-1..6`）

| 依赖 ID | 涉及能力 | 需协调的 Core 2.0 共享权威边界（含 Phase 7 补全） | 对应文档/源码证据 | 当前状态 |
|---|---|---|---|---|
| **`IDEP-P5-1`** | L1 交付期权威读取 API | 暴露只读、按 `(sessionID, seq, ordinal, callID, kind)`（Phase 7 `L1-AUD-02` 已在 `AuthoritativeUnitReader` 显式补齐 `ordinal int` 参数）的 `Session Store` 权威读接口，供 `NavIndex.SourceReader` 替代内存副本读（含伙伴调用头按优先级结构化裁剪保留 `edit_file` `path` / `patches[].path`） | [`05-memory-architecture.md`](05-memory-architecture.md), `l1_navigator.go`, `id10_l1_phase7_test.go` | `REGISTERED_FOR_CORE_2_0_COORDINATION` |
| **`IDEP-P5-2`** | Hint `ID-10` 生产接线、`copyFilter` 与 Recovery/Echo 闭环 | (1) `protocol/agent.go` 登记 `OriginCognitiveHint`；`internal/agent/loop.go` & `provenance.go` 在投递/解析 `OriginCognitiveHint`（含多源信封 `ResolveHintEnvelopeWithTargetRef`）时使用 Core 识别的 `tool:<req>:<call>` / `message:<sid>:<seq>` `TargetRef` 原子写 `derived_origins` 并在 Window W2 复检围栏（`P6-ID10-06/07/09`）；<br>(2) `internal/session/purge.go:502-510` `copyFilter` 增补 `'cognitive_hint'` 行清理，且工具解析回传遵循 `FormatPurgeSafeToolPayload()` 保证 `PurgeStep`+`VACUUM` 零密文留盘（`P6-ID10-08`）；<br>(3) 补齐未解析提示的 Recovery 行级 `edgeRows` 重投影、并行工具组闭组后插入（防 `window.ErrUnpaired`）及 `transcript.go:556` `OriginCognitiveHint` 推理 `Echo` 豁免（`P6-ID10-09`）；<br>(4) 研究态显式隔离开关 | [`08-typed-cognitive-hint-channel.md`](08-typed-cognitive-hint-channel.md), `hint_resolver.go`, `id10_l1_phase7_test.go` | **`PRODUCTION_BLOCKER_OPEN`**（原型 `EngineID10Wired=false`） |
| **`IDEP-P5-3`** | L2 WAL 快照事务与 `AssessCognition` 桥接 | Core `Session Store` 暴露单一只读事务接口读取 `source_fences.epoch`、`source_fences`、全部三张派生撤销表（`derived_origins` `source_kind='session'`、`session_relations`、`derived_origins` `kind='child_session'`，`L2-P6-08`）与当前 `WorkspaceFingerprint`，并与 `internal/knowledge/semantics.go` `AssessCognition` 共享 `EvidenceLevel`、`CoreMaxNodeDependencies=16`、`ValidTime.Overlaps` 与 `ValueDigest` 契约（`L2-P6-02`） | [`09-belief-revision.md`](09-belief-revision.md), `l2_sqlite_snapshot.go`, `l2_core_bridge.go`, `l2_phase7_test.go` | `REGISTERED_FOR_CORE_2_0_COORDINATION` |
| **`IDEP-P5-4`** | 每会话 L3 状态与 `NavIndex` 生命周期归属 | `runtime.Engine` 按 workspace 持有可丢弃 `NavIndex`（含 `derived_origins` 传递围栏闭包 `P6-ID10-01`，受 HP-P3 内存上限与 `Revoke`/`Purge` 失效控制）；`L3SessionTracker` 归属单次 `RunOwner` 瞬态态；DF-5 软提醒避开与 `verifygate` 重复触发 | [`04-target-architecture.md`](04-target-architecture.md) §5, `loop_min.go`, `l3_metacog.go` | `REGISTERED_FOR_CORE_2_0_COORDINATION` |
| **`IDEP-P5-5`** | 独立 Core 缺陷 `COG-EXPERIENCE-STEP-DEADLOCK` | Core 主线独立修复分支**优先采纳保守方案 A2**（保持 `apply_experience <= 8` 安全半径、提取侧显式标注 `>8` 步不可精确重放、拆分 `ChecksTruncated` 与 `StepsTruncated` 并对齐沙箱工具集；已补充方案 A1 背后的 5 处隐含卡点 `#C-H1..#C-H5`，`P6-AUD-DEADLOCK-01`） | [`19-core-defect-cog-experience-step-deadlock.md`](19-core-defect-cog-experience-step-deadlock.md), `experience_deadlock_spec_test.go` | **`OPEN`（Core 生产侧未改，独立移交 Core 主线）** |
| **`IDEP-P5-6`** | Core 2.0 演进分支 3 处 `ID-09` 历史冲突 | 集成至 `feat/core-2.0-final-completion` 或 `fix/core-p2-joint-remediation-20261202` 时，对 `internal/agent/callback.go`、`internal/agent/loop.go`、`runtime/hook_feedback_probe_test.go` 一律采用 Core 2.0 侧版本（功能与测试严格超集） | 下节 §10 三分支 `merge-tree` 实测与 Astra `CORE20_COMPATIBILITY.md` | `REGISTERED_FOR_CORE_2_0_COORDINATION` |

---

## 10. Phase 7 三分支 Core 2.0 `git merge-tree` 兼容性复核（2026-12-03，`P6-CORE20-01`）

- **范围纯洁性**：相对 `ae33f58`，本分支 `fix/cognitive-eca-phase6-audit-findings` 在 `internal/cogevo/` 与 `docs/cognitive-evolution/` 之外修改文件数严格为 **`0`**。
- **三分支实测矩阵**（在代码完备提交 `b26aebcf` 上实测；最终冻结提交仅增补 `docs/cognitive-evolution/` 文档，对三分支冲突集合零影响，最终冻结 HEAD 的精确 `merge-tree` 树哈希将在冻结交接报告中同步复验）：

| Core 2.0 目标分支 | 目标 Commit SHA | `merge-tree` 退出码 | `b26aebcf` 合成 Tree SHA | 冲突范围与处置路径 |
|---|---|---:|---|---|
| **`feat/core-host-contract-v1`** | `9ccc20075de0f07d472e2d250348a4cb66df616c` | **`0`** | `62fffcc8f4cb0a17462bb0cec4435a589a14a819` | **0 冲突**（仅适用此早期锚点，严禁外推至后续演进分支；`P7-DOC-01` 已修正 40 位完整 SHA） |
| **`feat/core-2.0-final-completion`** | `7240e8eefcc2398cc026793c2d520365f0d54d3e` | **`1`** | `84a67c2875001d35f572e0f7c27a66a391b5920a` *(含冲突树)* | 仅 `ae33f58` 继承的 3 个 `ID-09` 文件冲突（`internal/agent/callback.go`、`internal/agent/loop.go`、`runtime/hook_feedback_probe_test.go`）；`internal/cogevo/` 与 `docs/cognitive-evolution/` **0 冲突**；按 **`IDEP-P5-6` 一律取 Core 2.0 侧** |
| **`fix/core-p2-joint-remediation-20261202`** | `c127ad8d3cf6d4747b346535d2b56a5c395972c8` | **`1`** | `2bc43e92f40c1de4af4baad0807996711b592615` *(含冲突树)* | **完全相同的 3 处 `ID-09` 冲突**（0 新增冲突）；按 **`IDEP-P5-6` 一律取 Core 2.0 侧** |

> **生产集成总状态维持 `BLOCKED`**：源级合并路径清晰绝不等于生产就绪。在 `EXP-002-R` 在线因果验证获批跑通、且 Core 2.0 主线闭环 `IDEP-P5-1..6`（特别是 `IDEP-P5-2` `ID-10` 生产接线与 `purge.go` `copyFilter` 及 `IDEP-P5-5` 方案 A2）前，绝不启用任何生产路径接入。

