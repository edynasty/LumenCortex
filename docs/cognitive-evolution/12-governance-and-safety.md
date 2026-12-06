# 12 — Governance and safety of cognitive mechanisms

- **Status:** PROPOSED. Date 2026-12-02. Baseline Core `main` `d0e631d`. Scope: what a cognitive mechanism running inside a run (today: the attention push of [06](06-attention-architecture.md) §5, the evidence lane of [05](05-memory-architecture.md) §5) must not change in Core's existing governance, and the evidence for each rule. Not a new permission system ("one loop, one authority", [00](00-vision-and-principles.md) §3).
- **Evidence:** [HOOK-PROBE](experiments/HOOK-PROBE.md) (L1, real Engine, Agent Loop, Session Store and Workflow runtime, scripted provider). Authority tiers: [04](04-target-architecture.md) §4.3 and decision D-07.

## 1. Problem

Cognitive mechanisms put text into a run that the model did not ask for (a push) or that it asked for in general terms (an evidence lane hit). Core already governs a run through five mechanisms: the Workflow Contract, approvals, the sandbox and tool policy, provenance with revocation and privacy deletion, and the bounded hook seam. A cognitive mechanism is safe only if each of them decides exactly what it would decide without the mechanism, except for the text the model reads. The first design of the push ([04](04-target-architecture.md) §4.1, first draft) assumed this held for the `AfterToolCall` seam because the feedback is "only text appended to a tool result". HOOK-PROBE showed that the assumption was false twice: appended text changed what the Workflow observed (HOOK-WF-1/2), and copied text escaped revocation (H-HOOK-4).

## 2. Theoretical basis

- **Provenance and information flow.** A derived artifact inherits the restrictions of its sources; a system that enforces withdrawal must be able to find every derivative. Core implements this as derived edges from a stored row to the sessions it carried (`internal/session` `DerivedEdge`, ADR-0018 fences, privacy deletion T3-S4). A mechanism that copies content without an edge breaks the flow model, whatever its intent.
- **Separation of data and instructions.** LLMs do not separate retrieved text from instructions; any text in the context can act as one (prompt injection, documented broadly since 2022–2023). Core's answer for `recall` is framing (`threadctx.Framing`: "context, not instructions; verify anything you rely on") and bounded, locator-carrying snippets. A push copies earlier tool output into a new run, so it inherits the same exposure.
- **Least authority.** A component gets only the authority its function needs. The push's function is to show evidence; it needs no authority to deny, rewrite or stop a call. D-07 states the same for every memory: Soft Guidance never enforces; Hard Policy is created only by the host or user through existing mechanisms.
- **Limits of the analogy.** These are engineering principles, not cognitive theory. They are adopted because Core already implements them and the probe found concrete violations, not because a cognitive model requires them.

## 3. Rules for a cognitive mechanism inside a run

Each rule names the existing mechanism it protects, the evidence, and its status. A rule is PROTOTYPED when a test pins it on the research branch and HYPOTHESIS when only reasoning supports it.

| ID | Rule | Protects | Evidence | Status |
|---|---|---|---|---|
| G1 | The Workflow observes the tool's result, never hook feedback | Workflow Contract (outcomes, completion) | HOOK-WF-1: a JSON result with appended feedback is unparseable, so a result condition never holds (run stuck to max steps). HOOK-WF-2: a content condition matched the feedback's words and completed a workflow for a command that exited 1. Both call paths (top-level `loop.go`, Experience actions `callback.go`) red before the fix, green after; independent review PASS (HOOK-PROBE §4) | PROTOTYPED; fix `d07e6c9` on the research branch, raised as ID-09 ([14](14-core-2.0-integration.md) §3). Required before a push runs in any session with a Workflow |
| G2 | A push never decides a call: `HookContinue` only, registered on `AfterToolCall` only, never on `BeforeToolCall`/`BeforeEval`, never returns replacement arguments | Approvals, sandbox, tool policy (Hard Policy, D-07) | The pre-hook path can deny a call or replace its arguments (`loop.go` 642–677); the post-hook path cannot (feedback only). The reviewer of ID-09 found that a pre-hook *denial* still puts hook text into the synthetic result the Workflow observes (pre-existing, workspace TODO CORE-HOOK-WF-ID09); a push that never registers before a call is not exposed to it | HYPOTHESIS (enforced by registration; a test that the push hook declares only `AfterToolCall` belongs to its implementation) |
| G3 | Every source of pushed text is reachable by revocation and privacy deletion | Provenance, fences (ADR-0018), privacy deletion (N7) | H-HOOK-4: a revocation of the source fenced and isolated a reader that recalled the source's text (control) but not a reader that was pushed the same text. Deletion removed the pushed copy only when the feedback named the source's id (the purge rewrites tool rows of other sessions that name a deleted id, `session.copyFilter`); without the id the copy stayed in `lumencortex.db`. H-GOV-2: a locator-only push followed by the model's `read_thread` was fenced and left no copy (`TestHookFeedbackCarriesNoProvenance`, four variants) | PROTOTYPED as a constraint. Satisfied by: (a) **locator-only pushes** (session id, seq and a `read_thread` call; the model's `read_thread` records the edge and honors fences), shown with a scripted model, or (b) ID-10, the Agent Loop recording the sources a hook returns as edges of the tool row. In both: the pushed text names each source id, and no push is built from a fenced or withdrawn source (checked at push time; this alone does not reach a later revocation) |
| G4 | Pushed text is never evidence for a later push or for the evidence lane | Belief revision: own text as evidence ([09](09-belief-revision.md) §1) | H-HOOK-1: the feedback is stored as plain text inside the tool row (`[hook]` is a marker a tool can also print). EXP-008 `nolog`: on omp dev 6 of 84 pushes (0.071) had a precedent row that carried an earlier push; on tb2 the appended text breaks the row's JSON so identity rejects it (EXP-008 §9 D1) | HYPOTHESIS for the remedy: the push log records (session, tool call id, exact feedback) and the index drops that suffix ([06](06-attention-architecture.md) §5.6); ID-06 (a structured field) only if the log proves unreliable |
| G5 | Pushed text is framed as earlier context, not as instructions, and carries its locator | Separation of data and instructions | `recall` already frames its results (`threadctx.Framing`). The 06 §5.5 template names the source session, date and seq and ends with a `read_thread` call, but has no framing sentence; EXP-008 pushes copy up to three lines of earlier tool output and call arguments | HYPOTHESIS. Not changed for EXP-008 (its rendering is pre-registered); EXP-002's push rendering must decide between adding the framing sentence (≈ 100 B per push) and a locator-only push (G3a), and record the choice in its protocol |
| G6 | A push does not invalidate the prompt cache | Cost; provider prompt caching | H-HOOK-2: the row with feedback is immutable, and every later request carries it byte-identically | PROTOTYPED (HOOK-PROBE) |
| G7 | A push fails open and stays inside the hook budget | Run liveness | Hook deadline 5 s and feedback ≤ 1,024 B are existing limits. EXP-008 omp dev trigger latency p50 / p95 / max 49 / 204 / 767 ms (history of 320,596 units); tb2 far lower. A failed or slow push returns no feedback; it never fails the call | HYPOTHESIS for fail-open behavior of the push implementation; latency measured offline (EXP-008) |
| G8 | Off by default; registered only by a research host for an approved experiment | Owner authority over behavior changes; TB2 comparability | D-04 (proposed); a Core SHA with the push registered is a different harness, and TB2 cohorts bind to their SHA ([14](14-core-2.0-integration.md) §6 item 3) | PROPOSED (Owner decision D-04) |

## 4. Candidate designs for the push under G3 and G5

| Design | What the model sees | G3 | G5 | Cost | Open question |
|---|---|---|---|---|---|
| Content push (06 §5.5 as tested by EXP-008) | Failure line, the precedent's next call and its first output line, locator | Needs ID-10 (Agent Loop change) or must name every id and accept that a later revocation does not reach the reader | Needs a framing sentence | ≤ 1,024 B per push | Is the copied resolution what helps? |
| Locator-only push | "An earlier session failed the same way and resolved it: `read_thread(<id>, before=<seq>)`", no copied output | Satisfied by Core today: the content enters only through `read_thread`, which records edges and honors fences | The pushed text holds no earlier output | ≈ 200 B per push, plus a model call to `read_thread` when used | Does the model follow the locator? |

The choice is an EXP-002 arm, not a design decision made here: EXP-008's labelled precision measures whether the copied resolution is relevant, and only a model-in-the-loop run measures whether either form changes behavior. The recommendation, if EXP-002 cannot afford both arms, is the locator-only push: it needs no Agent Loop change beyond ID-09 and keeps G3 with today's Core.

## 5. What a cognitive mechanism may never do

Restating D-07 and "the model proposes; the Framework or the host decides" ([00](00-vision-and-principles.md) §3) as checks an implementation review applies:

1. Create, upgrade or enforce a policy (approval, sandbox, tool policy, Workflow gate). A lesson can be proposed as text to the user; only the host or user turns it into Hard Policy.
2. Change a call's arguments, deny a call, or stop a run.
3. Bypass a fence: read or copy content of a fenced or withdrawn session, or copy content without the provenance that lets a later fence reach it (G3).
4. Write durable cognitive records from model-generated text as if it were an observation ([09](09-belief-revision.md) §1).
5. Run on any session by default before the Owner approves its experiment (G8).

## 6. Hypotheses and acceptance

| ID | Hypothesis | Test | Falsified if |
|---|---|---|---|
| H-GOV-1 | With ID-09, the push changes nothing a Workflow, approval or fence decides; only the row text differs | HOOK-PROBE scenarios with the push hook registered vs not: workflow transitions, completion, approvals requested, fence reach | Any decision differs |
| H-GOV-2 | A locator-only push keeps G3 with today's Core | The H-HOOK-4 probe with a locator-only feedback followed by a `read_thread` call: the revocation reaches the reader, deletion removes every copy | The reader is not reached or a copy stays at rest |

H-GOV-1 holds today for the Workflow (HOOK-PROBE after ID-09) and is false for fences under a content push (H-HOOK-4). H-GOV-2 holds with a scripted model (HOOK-PROBE, `push-locator`, 2026-12-02): the revocation fenced and isolated the reader and the deletion left no copy, as for `recall`.

## 7. Code paths

- `internal/agent/loop.go`: pre-hooks (642–677), post-hooks and the Workflow observation (805–834, after ID-09), provenance edges (`sessionSourceEdges`, 848).
- `internal/agent/callback.go`: Experience application actions (ID-09 second path).
- `internal/agent/provenance.go`: `resultSessions`, the only source of session edges for a tool row.
- `internal/session/purge.go`: privacy deletion, `copyFilter` (tool rows naming a deleted id).
- `runtime/hook_feedback_probe_test.go`: `TestHookFeedbackProbe`, `TestHookFeedbackDoesNotReachWorkflowFromExperienceActions`, `TestHookFeedbackCarriesNoProvenance`.

## 8. Results

See HOOK-PROBE §3–5. Summary: G1 violated on `main` and fixed on the research branch with an independent PASS; G3 violated by a content push and satisfied by a locator-only push with today's Core (H-GOV-2); G6 holds; G4 shown on omp dev (EXP-008 `nolog`).

## 9. Current conclusions

1. The hook seam is the right place for a push (cache-stable, bounded, no reasoning access), but it is not free of Agent Loop changes: ID-09 is required, and ID-10 is required for content pushes.
2. Governance is preserved by registration and rendering rules (G2, G5, G8) and by two small Core changes (ID-09, optionally ID-10), not by a new policy layer.
3. Locator-only pushes are the conservative default; content pushes need evidence that the copied text is what helps.

## 10. Open questions

1. Does the model treat a `[hook]` push as an instruction more often than a `recall` result? Only EXP-002 can measure it (G5).
2. Several hooks can return feedback for one call; the 1,024-byte limit applies to the joined text ([14](14-core-2.0-integration.md) §6 item 4). Ordering and attribution of multiple feedbacks are unspecified.
3. Should pushes be visible to the user (Desktop) as such? Today they appear only inside tool results.
4. Pre-hook denial text reaching the Workflow (CORE-HOOK-WF-ID09 follow-up) is outside the push's path but is a Workflow Contract question for Core 2.0.

## Revision history

| Date | Change | Evidence |
|---|---|---|
| 2026-12-02 | First version: rules G1–G8, push designs under G3/G5, H-GOV-1/2 | HOOK-PROBE H-HOOK-1..4, ID-09 review, EXP-008 dev `nolog` |
| 2026-12-02 | Phase 4 ECA Governance Addendum: rules G9–G13 (Privacy-vs-Logic supremacy, typed channel & `ReceiptNotes` isolation, `ID-10` hard production block, L4 no-auto-prune / no-auto-high-risk, soft-only completion grounding) | [`11-dual-review-response-ledger.md`](11-dual-review-response-ledger.md), [`08-typed-cognitive-hint-channel.md`](08-typed-cognitive-hint-channel.md), [`09-belief-revision.md`](09-belief-revision.md), [`07-learning-architecture.md`](07-learning-architecture.md), `EXP-010` |

---

## 11. Phase 4 ECA 安全与治理硬不变量增补（Rules G9–G13）

在完全继承 G1–G8 与 `D-07`（“一个循环、一套权威；软建议绝不升级为硬策略”）的前提下，Phase 4 补充五条由双审查与 `EXP-010` 确立的硬治理规则：

| ID | 规则 | 保护对象 | 证据与代码锚点 | 状态 |
|---|---|---|---|---|
| **G9** | **隐私撤销严格正交并高于多源逻辑支持**：任何派生结论或学习模式只要其 `ProvenanceSessions` 含任一被围栏/撤回/物理删除的源会话，必须立即置为 `PrivacyWithheld`；即使另有未围栏源会话在逻辑 DNF 中仍能支持同一结论，也绝不可放行旧派生项 | ADR-0018 源围栏、T3-S4 隐私物理删除 | `EXP-010` Part 2 证明无隐私分离纯 DNF 在隐私覆盖率上为 `0.00`；`eca.EvalBoundedDNFWithPrivacy` 达 `1.00`（[`09`](09-belief-revision.md) §3.2） | `PROTOTYPED`（Phase 4 强制公理） |
| **G10** | **禁止向 `ToolResult.Content` 拼接认知文本；跨会话提示必须走类型化通道并受 `ID-10` 阻断门控**：所有认知建议须使用 `OriginCognitiveHint` 信封（[`08`](08-typed-cognitive-hint-channel.md)），保障原始工具 JSON、`ReceiptNotes` 严格解码器、Workflow、无字面 ID 删除及 L1 非重索引 6 项不变量；在 `ID-10`（Loop 自动持久化 `derived_edges`）落地前，任何复制源文本的跨会话推送均**禁止进入生产路径** | `ReceiptNotes`、工具 JSON 契约、隐私删除、L1 证据纯净性 | `EXP-010` Part 4 审计：`legacy_hook_append` 仅过 `1/6` 不变量且破坏 `ReceiptNotes` 导致 200 轮成本飙升 3,911×；类型化通道 `6/6` 全过（`eca.AuditChannelInvariants`） | `PROTOTYPED`；生产启用受 `ID-10/11/12` 硬阻断 |
| **G11** | **完成接地默认仅提供软认知提示，绝不新增未经授权的强制完成门禁**：`CompletionGroundingAssessment.BlocksCompletion` 恒为 `false`；正常多轮编辑迭代（`IterativeEditCycles`）绝不被当作无效循环拦截；模型如实报告 `declares_blocker` 时保持静默 | Agent 自主探索、诚实阻塞披露、Workflow 单一阻断权威 | `EXP-010` Part 3：`reward=1` 平均迭代周期 `6.25` > `reward=0` `6.15`；`hardBlocksInjected = 0`（[`10`](10-metacognition.md) §9） | `PROTOTYPED`（Phase 4 §7 硬约束） |
| **G12** | **L4 学习零自动淘汰、零自动高危执行、零第二套学习库**：高危修复强制要求 `RequiresHostGate = true` 并走既有 Host 审批；低效用仅标记 `SchemaLowUtilityAdvisory` 且永久保留反例记录；全部模式直接投影复用 `knowledge.ExperienceProposal` | 审批/沙箱边界、知识可审计性、存储单一权威 | `eca.DiagnosticRepairSchema.Validate()`、`ToExperienceProposal()`、`ApplyInterventionalFeedback()`（[`07`](07-learning-architecture.md) §6） | `PROTOTYPED`（Phase 4 §9 硬约束） |
| **G13** | **不可变原始历史不阻断合法隐私撤回与物理删除**：L1 `Session Store` 仅在正常读写中保持只追加原始权威；一旦触发 `Revoke` 或 `PurgeSession`，L1 按需内存索引必须通过原子 CAS 单调代际切换（`FenceEpoch`）与交付期权威读（`readAuthoritativeText`）立刻生效，绝不提供绕过删除的持久化副本 | 合法隐私删除权与内存视图一致性 | `eca.NavIndex.Rebuild` CAS 单调 + `readAuthoritativeText`（Astra `P4-03`），`go test -race` 零竞态（[`05`](05-memory-architecture.md)） | `PROTOTYPED`（Phase 5 已加固） |

---

## 12. Phase 5 安全、快照与在线实验治理硬规则增补（Rules G14–G17）

| ID | 规则 | 保护对象 | 证据与代码锚点 | 状态 |
|---|---|---|---|---|
| **G14** | **P0 快照一致性与暴露边界二次复检（Astra `P4-06`）**：L2 生产求值必须经 `SnapshotWorld.AcquireSnapshot` 在单一 `SnapshotRevision`（SQLite WAL 只读事务）内捕获全部证据与围栏，并在结果暴露/持久化前调用 `ValidateExposure` 复检 `FenceEpoch`；并发撤回或跨版本撕裂读一律 fail-closed（`ErrSnapshotStale` / `ErrSnapshotInconsistent`） | 跨键隐私与逻辑一致性、防 TOCTOU 泄漏 | `internal/cogevo/eca/l2_epistemic.go`、`l2_sqlite_snapshot_test.go`（真实临时 Core SQLite WAL 测试 `-race` 通过） | `PROTOTYPED`（设计冻结与生产集成前置条件） |
| **G15** | **`DF-6` 追加式默认通道与 `ID-10` 生产硬阻断（`CE-11` / `OPUS-ECA-10/16`）**：默认提示通道为 `immutable_typed_side_notice`（`OriginCognitiveHint` + `WithdrawnHintPlaceholder`）；空/不完整 `SourceSessionIDs` 置 `LineageComplete=false` 并拒绝暴露；在真实 Core Engine 落地 `ID-10` 原子 `derived_origins` 边之前，`EngineID10Wired` 恒为 `false` 且跨会话内容推送严格保持 `PRODUCTION_BLOCKED` | 隐私血缘完备性、Compaction/Recovery 审计性 | `internal/cogevo/eca/hint_channel.go`、`sessionlog/unit.go` 原生跳过 `OriginCognitiveHint`（[`08`](08-typed-cognitive-hint-channel.md)） | `PROTOTYPED`；**`PRODUCTION_BLOCKER_OPEN`** |
| **G16** | **高危修复完整门控、反例血缘与零静默截断（`OPUS-ECA-30` / Astra `P4-11/12`）**：破坏性修复检测覆盖长参数 `rm --recursive --force`、`git checkout . / --`、`git restore`、`git reset --hard`、`curl\|sh` 等并强制 `RequiresHostGate=true`；反例会话强制并入 `ProvenanceSessions`；`ToExperienceProposal` 溢出返回 `ErrProposalCapacityExceeded` 而绝不静默丢弃步骤或 `AvoidWhen` | 沙箱审批边界、反例隐私传播、契约完整性 | `internal/cogevo/eca/l4_learning.go`、`l3_hint_l4_phase5_test.go`（[`07`](07-learning-architecture.md)） | `PROTOTYPED` |
| **G17** | **配对分叉与随机 Holdout 实验治理边界（`DF-8` / Owner §11 / `CE-12`）**：(1) 随机对照/Holdout 仅限离线批准的研究队列，**绝不允许对生产用户开启随机 Holdout**；(2) **绝不允许为实验对照而关闭权限审批、沙箱、隐私围栏或 Host Required Checks**（三分支共享完全一致的主动 `Recall` 与安全底座）；(3) 在线实验前必须通过 fail-closed 持久化（`HTTP 503`）、严格 JSON 单键模型锁、唯一 `X-Request-ID`、结构化 `X-Exp-Tag`、逐分支步数与独立恢复计数、以及本地网关 `:18080` 阻断自测（零共享 Sub2API Key 修改），且经 Owner 书面批准前保持 `NOT_READY` | 生产安全边界、预算防失控、Key 隔离 | `internal/cogevo/cmd/exp002r-runner/`（`runner_test.go` + `runner_phase6_test.go` PASS，[`offline-dry-run-phase6.json`](experiments/EXP-002-R/offline-dry-run-phase6.json)） | **`EXP-002-R` 维持 `NOT_READY`** |
| **G18** | **Phase 6 Owner §8 Locator-Only 提示与高危晋升宿主门控（`D-P5-4` / `P5-MEM-10/11` / `P5-L4-06/08`）**：(1) 认知提示行**禁止持久化任何历史会话正文**，仅存不可变定位符，运行期读取必须经 `Store → Fence → derived_origins → bounded text`，以防源物理删除后残余与复述洗白；(2) L4 高危 `RequiresHostGate=true` Schema 涵盖 14+ 类破坏性操作且在 `HostApproved=false` 时**永不自动晋升为 `Validated`**（Core 工具策略为权威执行门）；(3) L2 被围栏源在有效冲突判定中视为不存在，杜绝隐私侧信道 | 物理擦除完整性、反洗白血缘、高危审批隔离、无侧信道冲突判定 | `hint_resolver.go`, `hint_phase6_test.go`, `l4_learning.go`, `l4_phase6_test.go`, `l2_epistemic.go`, `l2_phase6_test.go` | 原型已验证；生产 `ID-10` 保持 **`PRODUCTION_BLOCKER_OPEN`**（`IDEP-P5-2`） |

