# Core agent capability finalization

Overall status: **PARTIAL**. The isolated production Core candidate is
**INTEGRATION_COMPLETE_PENDING_INDEPENDENT_REVIEW**: full tests, affected-package
race, build, vet and both 103-request replays passed on its exact SHA. Desktop
backend compatibility did not pass, including against unchanged main. This
handoff is ready for an independent reviewer, not approval to merge or release.

## Identities and scope

| Input | Verified SHA | Disposition |
| --- | --- | --- |
| Local Core main | `b21049cee148d9273313de2eadd4e2ad29bc10a1` | Untouched, including Owner's AGENTS.md |
| Cognitive Core R5 integration | `185b7d91e2c760ebac537df20aac8a3b2c6ac920` | Ancestor of Notes and V2 |
| Notes / Context Space | `e87d97fffc1580ecb5db41ca20e94598829bef1a` | Independent PASS for **this** scope only |
| V2 code | `da92e0110bad03cc9b51a2a3fe3ef94219afdb04` | Kept, not independently accepted |
| V2 documentation HEAD | `1847465ffadc82af840e88c627a5170da9b0dad9` | First parent; historical full gate remains red |
| Stage 2 | `4b7a3547524c162bea94a6da08831e74a3420f91` | Second parent; CF-01/02 pending independent review |
| Integration merge | `1e205eee29bcd9876b4da2e23fe4aaf6f03fd5d5` | Normal merge preserving both histories; no wholesale ours/theirs |
| Final engineering candidate | `342b4b7962e324cfbb0aa7e6eb4071800ce6039e` | All integrated code and Go tests; later handoff changes are docs only |
| Configure evaluator infrastructure | `887e96ba522160d54047d4d90defb96e0f180693` | Separate parent `9eebfdd2462548fd1b12c7995d723afd5cdcdb68`; not a Core dependency |
| PyTorch prompt | `b8ce9f2ee918968f5de531df555ec227c11133d2` | REJECT integration; keep frozen offline evidence |

Worktree `wt/core-agent-capability-cache-finalization-20261125`, branch
`integrate/agent-capability-cache-finalization-20261125`. Receipts and manifest:
`bench/evidence/core-agent-capability-finalization-20261125/` in the parent
coordination workspace, outside Git. Prior manifests were verified in place:
Carbon cache 9/9, Carbon intelligence 10/10, V2 58/58, Notes review 62/62,
remediation 25/25, R5 main 308/308, Stage 2 16/16. No changes to these inputs.

Known combined surfaces: provider docs; agent loop, send and hub control;
Anthropic client, factory, response tests and wire; runtime verification.
The merge keeps legacy reasoning validation **before** cache policy marking,
CF-01 usage settlement and CF-02 separately admitted fallback, V2 host grant
projection and Notes' receipt-backed Context Space request reconstruction.
This is a code-path inspection, not an external acceptance verdict.

## Finding ledger

| ID | Impact, discriminating evidence and disposition |
| --- | --- |
| F-01 durable pause (P1, inherited) | `internal/agent/debug_control.go` unlocked the public `paused` snapshot before calling `runtime/hub_control.go` to insert `run_pauses`. A store refusal on unmodified Notes **and** V2 still advertised `debug.agent.state=paused` before any successful insert. This is a product contract violation, not a timeout in `awaitPause`. The new control persists before exposing the new revision; resume refuses a failed clear and can retry. A terminating run still distinguishes explicit cancellation from supervisor/Engine shutdown. No sleep-based repair. |
| F-02 freshness isolation test (P2, inherited clock dependency) | `runtime/cognition_workunit_freshness_test.go` tested isolation of two simultaneous readers using an uncontrolled five-minute wall clock. On **both** unmodified product revisions, a forced expired wall instant reproduces the same `unknown` assertion; holding X's age fixed while Y closes its unrelated failed episode preserves `current`; then expiring X alone produces `unknown`. The result query still filters check ID, workspace fingerprint, spec digest, approval epoch and qualified closed episode; run-bound reuse also requires its own evaluator/reader and fresh age. No SQL, applicability rule, governance threshold or production clock was changed. |
| F-03 DeepSeek alias (P2) | `provider/openai/wire.go` mapped `xhigh` to `max`, unlike the official Chat contract. The old local fixture verified forwarding, not the correctness of the alias. Expect high for xhigh, preserve explicit Max. No change to R5's omitted effort. |
| F-04 owned job lookup (P1) | `internal/agent/jobgate.go`: a failed authoritative lookup returned the same value as zero live jobs, accepting a model's final answer. An overlay on V2 reproduced `err=nil` on an injected database error. IMPLEMENTED `bbe32694d7e93799cb8710a00c6a01598c0f0a42`: report storage failure rather than success, preserve cancellation, do not ask the model again; actual active jobs still block. See `job-state-baseline-red.log` and `final-candidate.log`. |
| F-05 infeasible Auto effort (P1) | `internal/agent/send.go`: V2 rejected high at 4096 but the runtime still **selected** high for Auto. On the integrated pre-fix tree the real Engine failed the same loopback scenario before HTTP. IMPLEMENTED `342b4b7962e324cfbb0aa7e6eb4071800ce6039e`: use the adapter's optional output contract, candidate's advertised efforts/ceiling and remaining budget. In the new test Auto sends low (1024 thinking, 4096 total); an explicit high is refused without a second HTTP call. See `engine-auto-budget-{red,green}.log`; this is not a model-quality result. |

Scoped fixes: F-01 `1cd7f11b42a5fb28455e293463734dc8a6d9ca8f`,
F-02 `7ebfd96fe575d597077702c0f92116261c8d9e0b`,
F-03 `0cd351d8d9c5f91f507cb016755d67befe2b4710`;
combined HTTP conformance `e6e7e1f3abe6569b10b5f6df84968efa74581454`.
Finding owners' fixes are implemented/self-tested; independent closure is pending.
`blocker_matrix.py` uses read-only `go test -overlay` on the two input worktrees;
four pinned `matrix-7ebfd96-*.json` receipts preserve the final counterfactuals;
the initial four controls using the supervisor fixture are also retained.
The V2 test event timestamps span **15m04s** while its Go elapsed duration is
**2.55s**. This is consistent with a discontinuity in wall time; the frozen
failure did not record X's exact age, so the cause of that historical instant
cannot be independently identified. The controlled experiment establishes
the two behaviors separately; no green retry replaces the original red.

## Decisions and boundaries

| Area | Decision | Reason and independent checks |
| --- | --- | --- |
| Tool intelligence | KEEP_EXISTING V2 | Built-in specs, session-bound registries and policy grants feed `runtime/agent.go`; `internal/agent/send.go` projects each candidate's schemas; call dispatch rechecks grants. `TestToolCatalogsMatchAFullPolicyRun`, `TestCapabilityRegistryListsEverySource`, V2 prompt/fixture and MCP lifecycle controls distinguish existence, registration, readiness, grant, exposure and execution. A catalog entry is not a guarantee of suitability or success. No `tool_list`, second registry or startup language/empty-database filter. |
| Edits, verification, background work | KEEP_EXISTING V2 | `internal/editing`, `internal/toolset/v2_file_contract_test.go`, `internal/agent/jobgate_test.go`: reject stale/ambiguous edits, reread before retry, preserve anchors/ranges and active-job obligations. Reviewer/Verifier/claim tools require host options. `EffectivePrompt` is a preview, not authorization. Runtime evidence, not model text, decides task completion. |
| Prompts and orchestration | KEEP_EXISTING | Preserve V2 task vs conversation, custom instructions, bounded descriptions and policy/delegation statements. No PyTorch or other domain instructions. No mandatory cognitive/subagent/tool call. No speculative batching: a read may register an edit snapshot. No call-count loop killer. V1/V2 prompt and schema measurements are in the V2 handoff; bytes/tokens alone do not measure capability. |
| Cognitive Core, Context Space, future extensions | KEEP_EXISTING | Retain checked source lineage, reader-specific applicability, approvals and closed episodes, lifecycle, recovery and permission fences. Existing `pluginapi`, capability, lifecycle hooks and runtime events suffice. PLUGIN-005 DEFER until a real consumer; Notes is not a business-state database. |
| CF-01 accounting | IMPLEMENTED (Stage 2, not a new parser) | `protocol/usage.go`, `provider/internal/wireusage`, `config/cost.go`, `internal/agent/budget.go`, `runtime/verification.go`: input includes cached categories once; missing vs explicit zero and incomplete coverage remain distinct. Admission uses undiscounted/highest applicable input rate; settlement uses reported categories, estimates and unknown-price coverage. List-price estimates are not invoices. |
| CF-02 caching | IMPLEMENTED (Stage 2) | Default off; opt-in per model, `5m`/`1h`, eligible markers only. Exact structured marker-rejection HTTP 400 only; the loop admits a distinct unmarked attempt, subject to cancellation/budget. No adapter-side retry or tenant-wide compatibility assumption. `provider/anthropic/combined_policy_test.go` covers reasoning with marking on/off. |
| CF-03 continuation | KEEP_EXISTING / DEFER upstream optimization | Context Space keeps only opaque current-turn same-model data when required. Never persist or recover private reasoning. Different paths: Chat Completions serializes supported fields per adapter; Anthropic Messages has its own continuation contract; Responses is not a third Core wire implementation. No inferred `previous_response_id`/output-boundary reuse. Frozen cache counters and contiguous inputs cannot distinguish upstream placement, granularity, route, expiry or reuse through generated output. Requires matched provider-supported, attributable evidence before changing behavior. |
| CF-04 state projection | KEEP_EXISTING | Use only authenticated, complete, visible matching Notes receipts. Actual canonical Task State remains authoritative. No proof of equivalent safe or materially cheaper replacement for Work Units, workflow, steer/inbox, approval, permission or source changes. See `internal/agent/receipt_notes_fable_test.go`: rewrite/remove, forged, duplicate, persistence failure, external edits, repair, failover, truncated window, later run, workflow/units. Do not cache stale host authority across compact/resume. |
| CF-05 / CF-06 | KEEP_EXISTING / DEFER | The 70-case window experiment reduced resets but lost evidence groups; do not repeat the 67% hysteresis policy. No routing affinity, session-wide effort latch, paid warmup or keepalive. 98% overall / 99% steady-state are **targets**, not measured results. |
| Historical PyTorch | REJECT specialized prompt | Frozen counterfactual, same code/weights except unsupported additional normalization: 10/50 errors to 0/50. Explains that historical failure, not future model behavior. No official answer, preprocessing parameters, hidden tests or benchmark task strategy are given to an agent. |

## Configure infrastructure

**Configure: VERIFIED execution, not reviewer sign-off.** The unchanged
infrastructure candidate ran its 40 scanner/lifecycle/environment/transition
tests (1.528s), and a fresh Docker acceptance (`07c0e82b4a`) exercised the
production upload transition, not the scorer. A strict inventory covered
63 PIDs/3,090 FDs in **1.214s**, read 12 process identities and only 2 root
environments. The foreign namespace listener blocked before upload (2.099s).
SSH and nginx restarted on their original ports; all three verifier files
matched their digests, and tests-isolation evidence was CLEAN. The historical
1.154s figure is a different run. The native reader is image/source-bound;
only the trusted reader shares the target PID namespace. Birth and socket
witnesses, vanished-process handling, Rosetta argv normalization, environment
governance and strict timeout remain in the Harness, not production Core.
Evidence: `harness-control.log`, `harness-transition.log`, `docker-07c0e82b4a.json`.
The original implementation group does not sign its own independent PASS;
an external reviewer still decides whether to admit this infrastructure SHA.

## Protocol identity

R5's 103 main requests omitted `thinking`, `reasoning_effort` and `reasoning`.
80 responses reported reasoning-token usage; 23 did not. Omission is not zero;
neither the current official default nor any client-side replay identifies the
historical effective upstream effort. It is **UNKNOWN**.

- The [first V4.1 Flash model card](https://huggingface.co/deepseek-ai/DeepSeek-V4.1-Flash)
  reports Terminal-Bench **2.1**, 90.6 pass@1, DSH Minimal, maximum internal
  effort (100), 1M context, temperature 1.0/top-p .95. It is not an LC or TB2.0
  result. The [1017 card](https://huggingface.co/deepseek-ai/DeepSeek-V4.1-Flash-1017)
  reports other comparisons, including TB4.0 with Claude Code and DeepSWE v1.1
  with Mini-SWE-V2. Do not transfer the 2.1 figure to 1017 or LC.
- [Chat API](https://api-docs.deepseek.com/api/create-chat-completion/) and
  [thinking guide](https://api-docs.deepseek.com/guides/thinking_mode/):
  explicit `{"thinking":{"type":"enabled"},"reasoning_effort":"max"}` is a
  documented Chat encoding. The public Max label and the card's numeric
  setting are from different interfaces. `minimal` maps to low, `medium` and
  `xhigh` to high, and only explicit `max` selects Max on LC's upper ladder.
  Official direct endpoint documentation is not evidence about Sub2API or a
  particular commercial upstream. No shared key or global model setting changed.
- Traditional Anthropic budgets include thinking **inside** `max_tokens`:
  no silent legacy fold, no default-capacity growth without authority and
  verified model capacity. `config.DefaultOutput=4096` is a configured-planning
  fallback, not an assertion that the physical model's maximum is 4096.
  Adaptive encoding uses its own effort field and no fixed thinking budget.
- The default provider factory exposes an optional `protocol.EffortOutputPlanner`.
  No global provider-name switch. For classic Anthropic requests the available
  output can only shrink from the context reservation; input is estimated
  against the most expensive configured input category, with no assumed rebate.
  Auto selects among feasible advertised levels; explicit/default infeasible
  levels fail locally. It does not raise an unconfigured default on the
  assumption a particular upstream supports a larger output. The 64-token
  optional judge falls back before admission when it cannot fit or would be
  unmetered under a model-request/token/cost limit. The reviewer uses at most
  its 2048-token cap and the configured model output. Semantic verifier
  evidence/checks are distinct from reviewer model calls. A child has its own
  existing run budget; this is not a new aggregate parent/child monetary cap.
  Input estimates are not exact invoices or an unconditional promise against
  all run overshoot.

## Integrated checks

All results below refer to the code SHA in the identities table, not the passing
tests of either parent. Logs and JSON exits are keyed by its first 12 digits.
Existing R5 inputs are immutable; neither replay launches a trial.

| Check | Result and exact boundary |
| --- | --- |
| Core build / vet | VERIFIED, exit 0 / 0. `go build ./...` (14.42s), `go vet ./...` (4.31s). |
| Full Core suite | VERIFIED, first and only final invocation, exit 0 (1364.63s). `go test -count=1 -timeout=60m -parallel=2 ./...`: **44 packages passed, 6 had no test files**. Non-verbose package output is retained intact; no fabricated per-test totals or claims for opt-in integrations. |
| Affected-package race | VERIFIED, first invocation, exit 0 (1764.27s), all 10 packages; **no test-name filter**. Includes `config`, `protocol`, agent, session, editing, toolset, wire usage, both provider adapters and runtime. Not a claim for other OS/architectures. |
| Eight historical regressions | VERIFIED, 8 named top-level cases passed / 0 skipped, exit 0 (10.46s), identical selection as the Notes and V2 controls. This covers debugger, evaluator, jobs, LSP and shell. |
| Notes replay | VERIFIED, exit 0. **103/103** per-request projections; fixture compares emitted state to the frozen visible ledger/SQLite history, with matching negative control. No remote hit-rate estimate is used to pass. |
| Usage replay | VERIFIED, exit 0. **103/103** unique request IDs. Totals 4,468,489 input / 130,075 output; read reported on 101 requests (3,817,600 read tokens, denominator 4,456,419). Two missing reports not treated as zero; no cache-write double count. Historical counts only. |
| DeepSeek Max forwarding | VERIFIED, exit 0. Real Engine, isolated config, normal provider factory, read-only run, real local formal admission proxy, synthetic loopback SSE backend. Both sides saw identical body hashes, `max`, enabled thinking, configured 16384 cap and 17 offered tools. No secret or real model. Production gateway and actual upstream receipt/effort: **UNKNOWN**. |
| Desktop compatibility | BLOCKED, inherited. Isolated Git archives, same Desktop `4a6c2f3ebae95f7832f32f2bcac3471047fae508`. `go build -mod=mod ./internal/backend` exit 1 on pristine main **and** candidate, byte-identical diagnostic: `internal/backend/lsp.go:40` expects `LSPStatus`, Core returns `[]LSPServerStatus`. No Desktop edits, pin, frontend build or working Desktop release claimed. |

Tool surface: fixture tests compare every offered name/permission with prompt
preview/registry, actual model schemas with cost projection, and exercise
representative authorized executions and denied direct calls. This is not a
claim that every possible third-party plugin or external server was installed
or successfully executed. A source return, hidden tool or missing host is not a
new grant. No changes to MCP/Skills/LSP or the frozen V2 prompt for cache metrics.

The original development pause probe interruption (`item1-green.log`, empty)
is **not** a success; use `item1-internal.log`, `item1-runtime-green.log` and
the final full/race receipts. A development planner compile error likewise is
not a behavioral RED; `engine-auto-budget-red.log` is the behavioral RED.

## Seal and review

`bench/evidence/core-agent-capability-finalization-20261125/SHA256SUMS`: **60/60
verified**, manifest SHA-256
`a3d0dbd8a412534a24417afbf78506076610192a7b880fd9ff84b7098e83b754`.
Verify from that directory with `shasum -a 256 -c SHA256SUMS`. Raw eligible
Go gate output, the transport checksums, exact commands and exits, source
inventory, prior-manifest identities and controlled repros are in that package.
The handoff is separately identified by its Core Git commit, not included in
its own evidence hash. The evidence workspace is not a Git repository.

Reviewer: verify both integration parents and the absence of the two excluded
SHAs from Core ancestry. Review F-01 through F-05 and reopen controls on clean
archives; do not overwrite sealed receipts. Inspect the cache retry and effort
planning together, including partial usage and no-send paths. Review Configure
against its own parent, not against the production runtime. Desktop owner:
resolve the pre-existing backend LSP adapter contract as a separate change and
repeat the paired build before claiming cross-repository acceptance. No other
agent's tree, the dirty main AGENTS.md, existing credentials or frozen grades
were edited. No real model, formal TB2, push, main merge, tag or release.

## Separately authorized evaluation (not run)

**DEFER real Agent A/B.** Use an independent curator, blinded to V2 design and
R5 artifacts, to freeze fresh task repositories, operator scripts, checks and
hashes before the first run. Do not use the deterministic implementation
fixtures as performance samples. Proposed 24 paired tasks, two per stratum:
single-file change, cross-file migration, complex bug, structured edit under
concurrent change, tool composition, failed-tool recovery, numerical/algorithm
contract, long background process, historical experience with source withdrawal,
Context Space compact/resume, multi-part verification, changing workflow/grants.
Fixtures use benign development tasks, not copied official questions/solutions.

Primary endpoint: successes / all assigned tasks, where success requires the
frozen functional and permission checks, not a model declaration. Preserve
timeouts, incomplete/invalid trials and denominators, no replacement. Matched
seed/task/order, clean isolated workspace, identical model version/route,
effort, context/output limits, capabilities, deadlines and spend policy.
Counterbalance order and cold/warm conditions; separate unmatched routes and
missing-usage fractions. Report paired outcomes, discordant pairs, and
uncertainty (exact paired McNemar for success; paired bootstrap intervals for
per-task continuous differences), not just a mean or tool-call count.

Split factors: V1 vs V2 **prompt only** on identical engine/schema; then
description/edit contract with prompt fixed; then capability exposure with
policy fixed; then complete V1 vs complete V2 (multi-factor, no single-cause
attribution). Effort is a separate matched arm. A reviewer blinded to arm
codes effective tool choices relative to available alternatives, invalid
operations, recovery after first error, and whether verification exercises
acceptance criteria. Record time-to-verified-result, total inclusive input,
known cached read/write, uncached/unknown, output, local priced estimate and
attributable charge with coverage. No performance or cost claim before execution.

**DEFER formal TB2.** Local dataset manifest `bench/tb2-tasks.json` identifies
`terminal-bench@2.0` (89 tasks in export), Harbor 0.25.0. A chosen subset must
be named and its denominator frozen, never reported as all 89. Owner must
authorize exact new cohort, task manifest/hash, model `DeepSeek V4.1 Flash 1017`,
endpoint/route, Core/Harness SHAs and fixed explicit Max. Retain model alias vs
verified upstream revision separately, requested/effective/wire/confirmed
parameters, tool/permission profile, deadlines, token limits, response and
cost coverage. Local proxy/fixture proof is not production acknowledgement.
If identity/parameter forwarding is not attested, mark it UNKNOWN; do not use
the run for same-model/same-effort claims. No global configuration changes.

One formal run, concurrency 4, zero automatic retries or replacement trials;
fresh IDs, unchanged official tasks/verifiers/reward, no answer leakage.
Save every original slot, exception, unknown grade and actual result; report
all-slot and verifier-completed denominators separately. Never reuse R5's
authorization or overwrite its 2/4 certified and 2/3 graded outcomes. A changed
effort is a separate intervention; comparisons with R5 are not causal proof
of a harness improvement.
