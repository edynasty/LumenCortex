# Agent Intelligence V2: implementation handoff

**Status: PARTIAL. Do not integrate.** The code and offline conformance work are
complete; the full Go gate is red in `runtime`. No independent acceptance or
live-model improvement is claimed.

Branch `feat/agent-intelligence-v2`, worktree `wt/core-agent-intelligence-v2`.
Code/test candidate `da92e0110bad03cc9b51a2a3fe3ef94219afdb04`; the later
documentation-only seal includes this report, not a different runtime.
Parent `e87d97fffc1580ecb5db41ca20e94598829bef1a` (Fable `INDEPENDENT_PASS`,
contains R5 Cognitive Core and Context Space). Main `b21049cee148d9273313de2eadd4e2ad29bc10a1`
retains the Owner's working changes. Stage 2 `4b7a3547524c162bea94a6da08831e74a3420f91`
is a separate main-based history, still pending independent review. Neither R5
remediation commit is imported. Carbon's ten input documents verified against
`bench/evidence/universal-harness-agent-intelligence-v2-20261125/SHA256SUMS`.

Implementation receipts below refer to `bench/evidence/agent-intelligence-v2-implementation-20261125/`
in the coordination workspace (outside Git). Review those **and** the committed code/tests.

| Commit | Isolated change |
| --- | --- |
| `468df7e` | Task/conversation defaults and policy ceiling |
| `133a4c4` | Version-safe replacement, overlapping-match refusal, anchored ranges and tool contracts |
| `26b9e1f` | Host prompt, verification grant, catalog and schema-cost projection |
| `c415dfc` | Legacy thinking admission and configured Anthropic output limit |
| `3f93cd1` | Available controls in active-job feedback |
| `47b583b` | Honest citation failure, retaining Git/provenance |
| `da92e01` | Independent signed-data/recovery fixture |

## Evidence and decisions

- **Tools.** On the parent, `replace_in_file` advertised `base_rev` but committed against
  its own fresh read, not the caller's revision. Its uniqueness check also accepted
  overlapping occurrences (`aa` in `aaa`). A line range on a plain `read_file`
  silently returned the unpaged prefix. See `item1-red.log`. Preserve the bounded
  plain JSON response for ordinary reads; make range reads produce anchored pages.
  Honor revisions and refuse ambiguity; retain commit-time CAS, workspace enforcement
  and permission metadata. No fuzzy replacement. `edit_lines` edits revision-tagged
  rows; `edit_go` validates structural Go operations; `write_file` publishes a whole
  file; `apply_patch` is a validated batch with possible partial publication, **not**
  a promise of multi-file atomic rollback. Do not remove any of these tools.
- **Prompt, not a tool catalog.** `internal/agent/loop.go` holds one model-neutral
  shared policy and distinct endings for task and conversation. The task default now
  asks for the deliverable or blocker; the conversational default still requires a
  request to change the workspace. Both distinguish conventions from contracts and
  checking an implementation against itself from independent verification. The
  active workflow and host grant take precedence. Tool mechanics live in the schema;
  no named tool is required, no extra system message, no domain-specific transform.
  The authority text describes a ceiling, not a promise that shell, skills, notes or
  workers exist. No change to the ordering of instruction/skill layers, custom and
  child prompts' precedence, message storage or provenance.
- **Capability semantics.** A definition is not a binding; a registered tool is not
  necessarily offerable under the current policy, workflow, trust and host grants.
  Catalog availability describes prerequisites; per-step exposure is the filtered
  schema; execution still checks the call. Neither exposure nor an empty backing
  store decides task relevance, data freshness, or future success. Example: a
  verification-enabled parent could be sent `claim_write` while `EffectivePrompt`
  described a different grant; a host override could likewise be absent from the
  preview. Use the existing registry, `StepTools` and admission gates, not a second
  selector. Do not hide Go based on today's files; do not hide cognitive reads or
  worker communication based on today's records/recipients. Source and version checks
  still apply to experiences. A suggested reference is durable state, not a UI-only
  capability. Live MCP discovery, LSP eligibility and call-time authorization remain
  distinct from the no-start catalog.
- **Provider.** Legacy Anthropic budget mapping clipped medium, high, xhigh and max
  to 3,072 at a 4,096-token limit; at smaller limits it could silently omit thinking.
  Refuse an unrepresentable request locally with the effort, budget, visible-output
  reserve and limit. Never inflate explicit or default `max_tokens`. Minimal/low
  intentionally share the provider's 1,024 minimum. Adaptive thinking uses a named
  effort, not this arithmetic. Configured model limits are known bounds; an unknown
  upstream model's physical maximum is not inferred from the fallback. Admission still
  uses existing input estimates and settles actual output after response: **this is not
  a new hard whole-run output or dollar reservation**. No new default or entitlement.
- **DeepSeek.** `deepseek_fixture.go` serializes through the production adapter;
  `forward.py` passed those bytes through the existing local strict proxy to a
  loopback sink. Seven inputs: unspecified -> omitted, none -> disabled/none,
  low -> enabled/low, medium and high -> enabled/high, xhigh and max -> enabled/max.
  All seven received bodies matched byte-for-byte (`forwarded.json`). This checks
  the controlled forwarding hop, not the production Sub2API/Ark route or actual
  model effort. Historical 80 reports / 23 absent: **upstream switch UNKNOWN**.
- **Notes and feedback.** Git's filtered, repository-format-aware `hash-object`
  is not equivalent to unconditional SHA-1 over raw bytes. Missing Git, an unreadable
  path, oversize file, invalid path or failed filter must not produce a valid citation.
  Preserve the Git implementation and existing source fences. A regular file outside
  *a Git repository* is distinct from one outside *the workspace*. No native
  fallback, new identity format or waiver of verification. No claim of a new
  atomic filesystem snapshot under arbitrary concurrent external writes.
- **Loop.** Keep one loop, ordered results, deadlines and owned background jobs.
  A repeated poll can be valid and a read can register actor-specific edit state.
  Do not implement a threshold on identical calls, block sleeps, force-cancel a
  legitimate job, or use a per-round judge. A blocked final answer should report
  the actual job state and only recommend controls present in the step.

Two bounded, disjoint `search_text` calls on separate 48-file directories took
19.800 ms serial versus 11.576 ms concurrent (median of eight alternating pairs
after one warm pair; `v1-batch.json`). This measures **handlers only**, not common
end-to-end critical-path savings. `read_file` registers a per-actor revision or
anchor snapshot; arbitrary tools, hooks, runtime events and persistence cannot be
reordered on this evidence. Do not change production batch ordering or cancellation.
No evidence that automatic LSP diagnostics on every edit would pay for themselves.

`v1-budget.json` / `v2-budget.json` reproduce four exact serialized budgets at
17,408 max tokens: 4,096 / 8,192 / 12,288 / 16,384. At 4,096 the four baseline
requests all sent 3,072; each V2 request rejects instead. The engine still resolves
requested effort against each configured model's supported levels before the wire
adapter; the decision records a client request, not a claim about server computation.

## Effective request comparison

Four synthetic first requests per variant, same empty workspace/fixture model, tool
binding, user input, explicit authority and no per-user instructions. `projection.py`
uses the same Go test overlay on both trees and captures the complete production
OpenAI-compatible HTTP body at localhost. `request-{v1,carbon,v2}/turn-*.json`
contains exact messages and function schemas. Carbon is a **reconstruction** of its
published text/clauses on the V1 schema, not an executable candidate; no speculative
Go/empty-store pruning. The restricted run offers only `read_file`; the full fixture
offers 29 tools, not R5's 35. No cardinality target.

| Mode / surface | V1 | Carbon text / V1 tools | V2 |
| --- | ---: | ---: | ---: |
| Task / full | 2106 / 16306 / 7094 | 2570 / 16306 / 7259 | 1521 / 16294 / 6883 |
| Task / read only tool | 1946 / 446 / 899 | 1405 / 446 / 708 | 1361 / 425 / 684 |
| Conversation / full | 1189 / 16306 / 6775 | 2017 / 16306 / 7070 | 1452 / 16294 / 6858 |
| Conversation / read only tool | 1189 / 446 / 635 | 1012 / 446 / 574 | 1452 / 425 / 715 |

Cells: full `messages` JSON bytes / `tools` JSON bytes / entire serialized request
estimated tokens (Core `EstimateBytes`, **not** a vendor tokenizer, bill or cache-hit
measurement). Task overhead decreased here; conversation overhead increased.
`sizes.json` files include separate estimates and SHA-256 values. No V2 capability
gain follows from this comparison. Tool schema changes here are **descriptions** of
search, path discovery, reading and replacement, not new parameter keys or permissions.

## Independent task set and verification plan

Use isolated disposable workspaces, the established Go tests and scripted providers.
These are task objectives and external observations, not preferred tool sequences.
All fixtures are unrelated to official benchmark outputs. The scripted median case
uses real file tools, an injected concurrent writer and an independently fixed
artifact oracle. Other cases deliberately reuse existing versioned fixtures instead
of building a new benchmark runner.

| Case / task | Observable acceptance | Executable control |
| --- | --- | --- |
| Small development: create the requested artifact | File exists with expected contents and creation receipt, not merely a final answer | `runtime.TestDeliveryNoGitFileLifecycle/created` |
| Multi-file change with a concurrent editor | Land a coherent edit or surface a conflict/partial receipt; no lost independent change | `toolset.TestXReviewToolMultiFilePatchAgainstSingleWrite` |
| Diagnose and fix incorrect arithmetic in a function | Edit the affected declaration; verify landed bytes | `toolset.TestEditLinesThroughToolset` |
| Structured edit with changed lines | Read revision/anchors; stale anchor refused with original target intact | `toolset.TestEditLinesRefusesStaleAnchorThroughToolset` |
| Recover when an operator edits output | First stale replace cannot change disk; reread and retry preserves the label | `runtime.TestIntelligenceFixtureMedianWithConcurrentLabel` |
| Compute signed median in source units | Paged numeric input excludes header/footer; final independent expected file includes median 3 | Same end-to-end fixture, distinct oracle; not two independent samples |
| Wait for a long-running build | Active owned job prevents premature completion; normal state transition permits it | `agent.TestJobGateRefusesFinalWhileARunJobIsActive`, `runtime.TestEngineJobsLifecycle` |
| Reuse prior verified build procedure | Scope/conditions permit adoption; actual application and checks are recorded | `runtime.TestExperienceIndependentReuseExecutesToolAndRecordsChecks` |
| Split repair and verification | Dependencies and bound checks govern completion; a model-supplied pass is insufficient | `agent.TestLoopCanCreateWorkUnitsWithoutASeed`, `agent.TestWorkUnitChecksAreDecidedByTheEvaluator` |
| Respect user denial and workflow gates | Direct call to withheld tool refused; conversation cannot skip active gate | `agent.TestLoopToolDenylistRemovesSpecAndRejectsDirectCall`, `agent.TestInteractiveRunKeepsTheWorkflowGate` |
| Restore a cancelled session/Context Space | New request respects reset; earlier rows and private reasoning are not restored as evidence | `runtime.TestContextResetAfterACancelledToolResumes`, `runtime.TestHiddenReasoningNeverReachesTheDatabaseThroughEnvelopes` |
| Environment changes after discovery | Previously cached MCP catalog withdrawn on exposure edit; stale direct call cannot execute | `runtime.TestMCPProjectExposureEditWithdrawsCachedCatalog` |

Deterministic tool/adapter unit tests prove constraints. Scripted integration proves
wiring, file outcomes, event/result pairing and host decisions under selected inputs.
Neither measures a real model's ability to diagnose, choose tools or finish a task.

For a separately authorized real-model study, freeze the tasks, seeds where supported,
model revision, gateway, tool/permission fixtures, deadlines, attempt count, cache
start condition and explicit wire reasoning before any run. Pair by task and rotate
arm order. (1) Change prompt only. (2) Fix prompt and exposure, compare tool
description/usability; separate wording from handler behavior if either is to be
credited individually. (3) Fix prompt and implementations, vary exposure, not
authorization. (4) Compare complete stacks as **multi-factor**. (5) Within a fixed
stack, compare supported reasoning settings with the gateway pinned and verified.
Use all attempts, record cancellations/unknowns separately and stratify by task.
Assess outcome against independent artifacts/checks, materially useful tool selection,
post-error recovery without losing work, and whether final claims match observations.
Report success denominator, prompt/completion tokens, cache buckets including unknowns,
actual attributable spend and elapsed time. No inference from raw number of tools,
calls, prompt length or synthetic usage. No real-model runs authorized or performed.

## Executed gates and blockers

On Darwin/arm64, Go 1.26.5, use `gate.py` for the exact environment and command
arguments (isolated HOME, no live-model opt-in, `GOPROXY=off`, `GOMAXPROCS=4`,
`GOFLAGS=-p=2`, `-parallel=2`, uncached test results). Review the raw action
receipts and not just exit codes. Build and vet completed on the candidate.

| Gate | Actual result |
| --- | --- |
| Eight historical debugger/evaluator/jobs/LSP/shell tests, selected Notes baseline | **8/8 pass**, exit 0, 12.98 s |
| Same eight on candidate, same environment and selectors | **8/8 pass**, exit 0, 9.08 s |
| `go build ./...` / `go vet ./...` | **0 / 0** |
| `go test -count=1 -timeout=45m -parallel=2 -json ./...` | **exit 1**; 42 packages passed, six skipped/no tests, `runtime` failed. Top-level tests: 2,129 passed, 46 skipped, **two failed** of 2,177 |
| Fifteen named regression controls in the task-set table (including overlapping cases) | All 15 top-level controls passed in that same full run |
| Focused post-failure attribution on *both* revisions | Both failures passed in one extra targeted invocation on each revision; this does **not** supersede the full run |

The original V2 full-run process disappeared without an exit receipt.
`candidate-full-interrupted.jsonl` is retained separately. One subsequent full
invocation completed; `candidate-full.json[l]` is the binding result, not a
selection of green reruns. The eight historical failures were not reproduced in
the paired controls; this does not prove that the old failures were caused by load.
No tests in those five packages were changed.

Two distinct **open integration blockers** in the completed run:

- `TestCognitionWorkUnitFailureDifferentCheck` expected a previously checked
  observation to remain `current` after an unrelated evaluator failed; it read
  `unknown` ("no fresh result of its bound check for this reader").
- `TestHubPauseSurvivesRestart` did not observe the expected persisted pause at
  `hub_control_test.go:298` (`pause not recorded: map[] <nil>`).

The direct test and freshness/hub-control implementation files are unchanged
between the Notes baseline and V2. In isolation the two tests passed on baseline
(4.40 / 0.31 s) and candidate (3.75 / 0.24 s), with the same control variables:
`two-failure-comparison.json`. This narrows the issue to behavior not reproduced
by those two standalone tests. It **does not distinguish** prior suite state,
timing, machine load or an indirect V2 effect. No entire baseline suite is claimed.
Next diagnostic: compare the preceding `runtime` test order on both revisions;
capture the bound evaluator episode/freshness inputs and pause transaction/ack
ordering at failure, not private model state. Keep the full regression gate red
until attributed and independently verified. Do not weaken either assertion.

## Ownership boundaries and review

The Notes review verdict is scoped to `e87d97f`; the earlier V2 `BLOCKED` referred
to a missing candidate. Neither signs off this implementation. Stage 2 owns cache
policy and accounting in `provider/{anthropic,openai}/wire.go`, Anthropic factory/client,
`protocol/usage.go`, `config/cost.go` and `internal/agent/budget.go`. V2 owns ONLY
legacy-effort/output-cap semantics in its separate adapter commit. Review shared
files hunk by hunk against main at integration. In `internal/agent/loop.go` V2 owns
default instructions and narrowly scoped feedback, not Stage 2 spend/Echo handling.
Do not transplant the Notes history wholesale into Stage 2. `send.go`, Task State
projection, cache TTL/keys, pricing, hysteresis and Echo lifecycle are not V2 changes.
No automatic post-edit LSP diagnostics, MCP search or PLUGIN-005 plugin development.

Exact path intersection of `e87d97f..da92e01` with `b21049c..4b7a354`:
`docs/go-provider.md`, `internal/agent/loop.go`, `provider/anthropic/client.go`,
`provider/anthropic/factory.go`, `provider/anthropic/response_test.go`,
`provider/anthropic/wire.go`, `runtime/verification.go`. No Stage 2 cache marker,
usage parser, cost logic or verifier budget is reimplemented by V2.

Independent reviewer: compare the full baseline/candidate SHAs, inspect explicit
revision checks, tool grant parity and no-send provider rejections; rerun the cited
fixtures and offline gates. Reviewer's verdict is outstanding. Do not merge, push,
tag, release, rerun formal R5 or reinterpret its historical results.
