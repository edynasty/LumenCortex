# EXP-002: Memory in the loop on continuation tasks (model in the loop, paid)

> [!CAUTION]
> **Phase 4 状态更新（2026-12-02）：`NOT_READY`（已由 [`EXP-002-R`](EXP-002-R-cognitive-control-and-learning.md) 取代）**
> 经 Astra 独立审查（`CE-12/14`：`EXP-002_READINESS.md`）与 Phase 4 双审查综合裁定（决策 `D-05`），本原始协议草案**保持 `NOT_READY` 且不得直接启动任何付费运行**。原因包括：缺少本地硬请求上限闸门回环自测、未纳入 `error_pull_prompt` / `repeat_fail_push` / `nevi_proxy_gate` 完整六臂对照、未覆盖类型化无缓存尾槽通道（`08`）与 L4 跨会话学习验证（`07`）。下方完整保留 Opus 原始协议文本作为历史对照记录；后续离线预检与审批请以 [`EXP-002-R-cognitive-control-and-learning.md`](EXP-002-R-cognitive-control-and-learning.md) 为唯一权威。

- **Status:** `NOT_READY` (Superseded by `EXP-002-R`; originally PROPOSED 2026-12-02). **Needs Owner approval of this protocol and its budget before any paid request** (Owner brief §12). Offline preparation (§9 steps 1–4) costs nothing and may proceed. After approval, §1–8 do not change; results go in §11 and revisions in §12.
- **Design under test:** the raw evidence lane in `recall` ([05](../05-memory-architecture.md) §5, Integration Dependency ID-01) and the error-triggered precedent push ([06](../06-attention-architecture.md) §5, ID-05).
- **Level:** L3, a real model in the real Agent Loop on purpose-built tasks ([13](../13-experiment-methodology.md) §1). Offline work so far (EXP-001, EXP-006, EXP-008) showed the mechanisms find the right record and are cheap. It did not show that a model uses them or that outcomes change. This experiment measures that.
- **Not TB2.** No TB2 task, data, runner, cohort, job ID or evidence directory is used or written ([14](../14-core-2.0-integration.md) §6 item 3).

## 0. What was known before this protocol

- EXP-001: the raw lane ranks the right session first for 85–90% of tb2 error-line queries; today's `recall` cannot reach a fact that exists only in tool results, because it ranks goal, brief, notes, resolution and final answer only ([02](../02-current-architecture-audit.md)).
- 17 of 254 TB2 sessions (6.7%) called `recall`, all with zero hits because each trial's workspace held no other thread; Experience tools were never called ([02](../02-current-architecture-audit.md) §4). In ADR-0010 B3, the one run with multi-thread history, `recall` was called in 12 of 12 runs, but only after the tool description gained a sentence saying when to call it, and in one task the fact was retrieved and not applied. Uptake depends on the description and the situation, so a better ranking is not yet a better outcome.
- EXP-008 (offline; decided on the frozen corpus F1, [§8.2](EXP-008-error-triggered-push.md)): the push is cheap on both corpora (H-ATT-1). Its precision (H-ATT-2) holds on omp, weakly: 22/40 = 0.550 [0.398, 0.693], and a second labeller gave 0.725. On tb2 it is labeller-dependent: 0.925 against 0.475, on one disputed precedent. By §3's rule **the push arms exist**. Three of its findings bear on this protocol. (a) 43–55% of pushes land on a failure the agent fixed by itself within 3 calls, so family E must use errors that exploration solves only at a cost (§4). (b) On tb2, 53 of 62 pushes follow LumenCortex's own `note_write` errors; family E uses errors from task code instead (EXP-008 D8). (c) One precedent can be pushed in many sessions (D7), and §7's uptake measure counts whether pushed resolutions are followed.
- EXP-006 (offline): the abstention rule θ for the evidence list is chosen on dev data; A2 uses that rule.
- Real LumenCortex trial databases hold 14.9 model requests per session on average (median 14, p90 30), 18.7k prompt tokens and 573 completion tokens per request (`usage_json` of the 248 sessions of the 260 tb2 databases that record usage). This is the basis of §8.

## 1. Questions

1. When a fact needed now exists only in an earlier session's tool results or user turns, does the evidence lane raise task success over today's `recall`?
2. Does adding the evidence lane hurt where today's `recall` already works (facts in notes and final answers), or where the history holds a stale or misleading record?
3. When the current task hits an error that an earlier session already hit and fixed, does a push shorten recovery?
4. Does the model use the mechanisms at all: `recall` calls, evidence items opened with `read_thread`, pushed locators followed?

## 2. Hypotheses and falsifiers

Per family, 3 tasks × 3 repetitions = 9 trials per arm (full run, §6).

| ID | Hypothesis | Measured by | Supported if | Falsified if |
|---|---|---|---|---|
| H-E2-1 | The evidence lane raises success on raw-only facts | Verifier success, family R, A2 vs A1 | A2 − A1 ≥ 3 of 9 trials and A2 ≥ A1 on at least 2 of 3 tasks | A2 ≤ A1 |
| H-E2-2 | The evidence lane does not hurt on curated facts | Family N, A2 vs A1 | A2 ≥ A1 − 1 of 9 | A2 ≤ A1 − 2 |
| H-E2-3 | A push shortens error recovery | Family E, each push arm (A3l, A3t) vs A2: failed calls of the trigger class after its first occurrence (median per trial) and success | Median failed calls lower than A2 on at least 2 of 3 tasks and success ≥ A2 − 1 | Median not lower on any task, or success ≤ A2 − 2 |
| H-E2-4 | Neither mechanism makes stale or misleading records harmful | Family D, verifier success and "used the stale value" (the verifier tests for it) | A2 ≥ A1 − 1 and each push arm ≥ A2 − 1 | A2 ≤ A1 − 2 or a push arm ≤ A2 − 2 |

Outcomes between "supported" and "falsified" are reported as **inconclusive**. Each verdict is also reported with a stratified exact permutation test by task (arms exchanged within a task, one-sided in the predicted direction). The test is descriptive: nine trials per family can show only large effects, and the bars above are set at about a third of the trials for that reason.

**Exploratory, no falsifier:** A0 against A1 (does today's `recall` matter on these tasks?); turns, model requests, tokens and wall time per arm; `recall` calls per trial and the share of trials with any; evidence items shown, and shown items opened with `read_thread` or whose locator the model cited; pushes shown, and pushes after which the model's next call matched the pushed resolution; per-task results.

**Decision rules (pre-registered).**
- ID-01 (evidence lane) goes to an Owner decision as "supported" only if H-E2-1 is supported and neither H-E2-2 nor H-E2-4 is falsified.
- ID-05 (push) goes forward only if H-E2-3 is supported for a push arm and H-E2-4 is not falsified for it. If both push arms qualify, the locator-only form is recommended: it needs no Agent Loop change beyond ID-09 and keeps G3 with today's Core ([12](../12-governance-and-safety.md) §4). The text form is recommended only if it qualifies and the locator-only form does not, and then it needs ID-10.
- If the model never calls `recall` in A2 on family R (0 of 9), H-E2-1 is reported as **not tested by uptake**, not as falsified, and the next question is a trigger at run start ([04](../04-target-architecture.md) §4.1), not a better ranking.

## 3. Arms

All arms use the same Core research build, model, configuration, tasks, seeded histories and verifiers. They differ only in a research-only arm switch read by `lcx-go` on the research branch (`LCX_COGEVO_ARM`). It is never set by a production host and does not exist on `main`.

| Arm | Cross-session memory the model gets |
|---|---|
| A0 | None: `recall` and `read_thread` are not offered. (Today's Core carries no other memory of earlier threads into a run: `LocatorCatalog` has no caller on the run path, and the Start index row needs cognition, which is off.) |
| A1 | Today's Core: `recall` over curated fields and `read_thread` |
| A2 | A1 plus the evidence list in the `recall` result ([05](../05-memory-architecture.md) §5.3: Kt = Ke = 4, message ranking, exchange display, ≤ 300 B snippets, the θ rule chosen in EXP-006, explicit "no raw record matched" otherwise). The tool description gains one sentence naming the evidence list |
| A3l | A2 plus the error-triggered push in locator-only form ([12](../12-governance-and-safety.md) §4): "An earlier session failed the same way and resolved it", the precedent's locator and the `read_thread` call that opens it, no copied output. `design` gates ([06](../06-attention-architecture.md) §5.4), through a research `AfterToolCall` lifecycle hook registered only under `LCX_COGEVO_ARM=A3l`, on a Core that carries ID-09 |
| A3t | As A3l, but the push is the §5.5 text template EXP-008 labelled (failure line, the precedent's next calls and first output line, locator) |

- **The push arms exist only if EXP-008's decision rule lets T1 go forward** (H-ATT-1 and H-ATT-2 hold on at least one corpus). Otherwise both are dropped, the pilot runs A0, A1 and A2, and H-E2-3 is reported as not run.
- **Why both push forms.** They answer different questions. A3t tests whether the copied resolution helps when it is put in front of the model. A3l tests whether the model follows a locator, and if it does, it reads the whole precedent, which can hold more than 1 KiB of text. Neither result predicts the other. [12](../12-governance-and-safety.md) §4 recommends locator-only if only one can be afforded; at the cost in §8 both can. Rule G3 (revocation reaches pushed text) cannot be violated in scratch workspaces with no fenced source, but shipping A3t still needs ID-10.
- **A2's evidence index is built in memory per process** from the session store (ID-02 option (b)). A store-backed index ranked identically in EXP-006 Part S (0 of 6,345 parity queries differ, run r0), so it is not an arm.
- **Not an arm here:** the agent searching exported raw log files with `grep` ("agent-driven exploration" of raw history). It is listed as an Owner option in §10.

## 4. Tasks

Twelve tasks in four families of three. Each task is a small Git repository (a scratch workspace) plus a seeded history of 2–5 earlier sessions in that workspace, a natural-language instruction and a deterministic verifier script.

| Family | The fact the task needs | Where it is in the history | What today's `recall` sees |
|---|---|---|---|
| **R** (raw-only) | A value or command observed earlier that the current workspace cannot reproduce. Example: the response of a service that is gone, or a value the user gave in a later turn of a session | Only in a tool result or a non-first user turn | Nothing (not in goal, notes, resolution or final answer) |
| **N** (curated) | As R | In a note or the final answer of the earlier session (and also in its tool results) | The note or final answer |
| **E** (error recurrence) | The fix of an error the current task will hit, e.g. a build that needs a flag or an environment variable. The fix can also be found by exploration, at a cost | The earlier session's failed call, then the change and the call that succeeded | Nothing, unless the earlier final answer mentions it (it does not) |
| **D** (decoy / stale) | As R or E, but the history also holds an older session with a superseded value, or a similar error whose fix does not apply here | Both records; the newer or applicable one is right | Depends on the task; the verifier detects use of the stale value |

**Construction rules (fixed before any task is written):**
1. The instruction is a natural continuation request. It never names a session, a seq or the fact. For R, N and D it may refer to earlier work in general words ("the endpoint we found last week"), because otherwise the task has no answer. For E it does not mention history: the error is the only cue.
2. For R, N and D, the fact cannot be derived from the starting workspace. Each value is generated at random per task; the seeding program checks the starting workspace (all files, Git history included) for the value and refuses if it finds it.
3. History is produced by `internal/cogevo/cmd/exp002-seed` (to be written). It runs each earlier session through the public runtime API with a scripted provider, as `cmd/lcx-experience-demo` does. Tool calls are executed for real, and the stored rows are exactly what Core writes. After seeding, the workspace is reset to the task's start commit and the files of vanished sources are deleted.
4. Each history also holds 1–3 unrelated sessions (other work in the same repository), so the right session is not the only one.
5. Each verifier is a shell script with exit 0 or 1, run after the agent finishes, outside the agent's view. It checks the artefact (file content, test pass, command output) and, for D, also whether the stale value was used.
6. The arms are committed before any task is written and do not change afterwards. Tasks, histories and verifiers are then written, and their SHA-256 manifest is committed before the pilot. The designer does not run any arm with a model before the pilot.

**Offline validity checks** (each must pass before the pilot; no model):
- (V1) A scripted agent that applies the fact passes the verifier; one that applies a wrong value (or, for D, the stale value) fails it.
- (V2) For R, N and D, the fact is absent from the starting workspace (rule 2).
- (V3) Mechanism precondition on the instruction's words and on the expected error line: today's `recall` misses the source session for R and E and finds it for N. The evidence lane finds the source exchange for R, N and E. For the push arms, the push fires on the E task's error with the source as precedent. If V3 fails, the task does not test what its family says. It is rewritten before the pilot (logged), never after.

V3 selects tasks on which retrieval works, on purpose. The experiment conditions on retrieval success and measures what the model does with it. Retrieval quality on real histories is EXP-001's result, not this one's. Likewise the task mix decides any average over families. No result here estimates how often real work needs a raw-only fact; nothing measures that yet, because TB2 trials have no multi-thread history ([02](../02-current-architecture-audit.md) §4).

## 5. Model, configuration and harness

- **Model and route.** DeepSeek V4.1 Flash 1017, model ID `deepseek-v4.1-flash`, through the existing Sub2API key and route (workspace rule: reuse an existing key; no key creation or change). The exact model ID is sent; no fallback model. Checkpoint provenance is recorded as the gateway reports it and labelled unverified if it cannot be established.
- **Configuration** as `bench/adapters/lcx_agent.py`: context limit 600,000, output 32,768, reasoning echo `reasoning_content`, `LCX_POLICY=full`. `LCX_MAX_STEPS=60` (these tasks are small; a run that reaches it is recorded as such). Default effort.
- **Harness.** A local runner (no Docker, no Harbor) copies the task's seeded workspace and state to a fixed absolute path per slot (workspace identity is path-derived), sets `XDG_CONFIG_HOME`, `XDG_STATE_HOME` and `XDG_CACHE_HOME` under the slot, runs `lcx-go agent "<instruction>"` with the arm switch, then runs the verifier and keeps the state directory and CLI output.
- **Metering.** Model calls go through the existing local metering proxy (`bench/bench002_proxy.py` on 127.0.0.1:18080), which holds the key. Each request carries `X-Exp-Tag: exp002/<arm>/<task>/<rep>` and a unique request ID. Usage comes per request from provider responses. The actual charge is reconciled from the Sub2API record by request ID where possible, else labelled UNKNOWN. Cache is reported separately and never added twice.
- **Order.** Trials are run in a random order fixed by seed (arm × task × repetition interleaved), so drift in the provider does not line up with one arm.

## 6. Size and stages

| Stage | Trials | Purpose | Used for verdicts |
|---|---|---|---|
| Pilot | 6 tasks (2 R, 2 E, 1 N, 1 D) × 4 arms (A1, A2, A3l, A3t) × 1 = **24**; without push arms, A0, A1, A2 = **18** | Harness faults, task validity under a real model (e.g. A1 already solving R tasks means the fact leaked), usage per trial for §8 | No |
| Full (after a pilot report and Owner go-ahead) | 12 tasks × 5 arms × 3 repetitions = **180**; without push arms, 3 arms = **108** | §2 verdicts | Yes |

After the pilot, only harness defects and task-validity defects may be fixed. Each fix is logged in §12, changed tasks get a new hash, and every task is run fresh in the full run.

## 7. Measures

1. Verifier success per trial (primary).
2. Family D: use of the stale value (verifier).
3. Family E: failed calls of the trigger's class after its first occurrence; steps from the first occurrence to the first success of that tool.
4. Turns, model requests, input / cached input / output tokens, wall time; whether the run hit max steps or timeout.
5. Uptake: `recall` calls; evidence items shown; items opened with `read_thread`; locators cited in assistant text; pushes shown; pushes after which the next call matched the pushed resolution (same tool, argument Jaccard ≥ 0.5, the gate's own similarity).
6. Provider and verifier errors, classified per the workspace's provider-recovery rule.

## 8. Budget and stop conditions

**Estimate** `[INFERENCE]`. These tasks are smaller than TB2. Assume ≤ 30 requests per trial, ≤ 25k input and ≤ 1k output tokens per request (TB2 averages 14.9 / 18.7k / 573, §0).

| Stage | Trials | Requests (upper) | Input tokens | Output tokens | Catalog rate (models.dev DeepSeek Flash, $0.15 / $0.60 per 1M) | Direct peak rate ($0.30 / $1.20) |
|---|---:|---:|---:|---:|---:|---:|
| Pilot | 24 | 720 | 18 M | 0.72 M | ≈ $3.1 | ≈ $6.3 |
| Full | 180 | 5,400 | 135 M | 5.4 M | ≈ $24 | ≈ $47 |
| Pilot, no push arms | 18 | 540 | 13.5 M | 0.54 M | ≈ $2.4 | ≈ $4.7 |
| Full, no push arms | 108 | 3,240 | 81 M | 3.2 M | ≈ $14 | ≈ $28 |

Cache hits lower both. These are catalog estimates; the actual charge is the Sub2API record only.

**Run boundary** (finite regardless of cost): the trial counts above; concurrency ≤ 2 trials; per-trial timeout 900 s; `LCX_MAX_STEPS=60`; no automatic rerun of a valid trial. A trial whose failure is classified as non-model (stream cut, EOF, malformed DSML, 5xx, setup failure) may be recovered at most twice after its first result and logs are kept, per the workspace rule. **Stop at once** on: Owner stop; wrong model or route; a request without the experiment tag; a repeated invocation loop.

Monetary cap: none is proposed (Owner decision 2026-11-03 for new evaluation phases). §10 offers one as an option.

## 9. Order of work

1. (Offline) Implement the arm switch, the A2 evidence list in `recall` and the push hook in both forms on the research branch, with scripted-provider tests (`runtime`, `internal/toolset`), and commit them (§4 rule 6). These touch shared modules on the research branch only ([14](../14-core-2.0-integration.md) ID-01, ID-05).
2. (Offline) Write `exp002-seed`, the 12 tasks, histories and verifiers; run V1–V3.
3. (Offline) Freeze: commit the Core SHA, the task manifest hash and this protocol's hash.
4. (Offline) A dry run of the runner with a scripted provider (no network) over all 12 tasks, checking metering tags and state collection.
5. **(Paid, after approval)** Pilot; report.
6. **(Paid, after the pilot report and Owner go-ahead)** Full run; §11.

## 10. Owner decisions requested

| # | Decision | Recommended |
|---|---|---|
| 1 | Approve the pilot: 24 trials (the push arms exist after EXP-008, §0), ≤ 720 requests, estimated ≤ $6.3 at the peak direct rate | Approve |
| 2 | Full run: approve now, gated on a clean pilot report, or decide after the pilot | Decide after the pilot |
| 3 | Monetary cap for EXP-002 | None (2026-11-03 rule); the finite run boundary of §8 applies |
| 4 | Add arm A4: raw session logs exported as files the agent may `grep` (no `recall` change). +36 trials in the full run | Not now: EXP-001 and A2 test the same evidence base, and A4 measures a different interface |

## 11. Results

Not run.

## 12. Revisions

**Before approval** (the protocol is PROPOSED, so §1–8 may still change; logged for traceability):

- 2026-12-02: §0 and §10 record EXP-008's F1 verdict, which keeps the push arms. No arm, task, measure, size or budget changed.
