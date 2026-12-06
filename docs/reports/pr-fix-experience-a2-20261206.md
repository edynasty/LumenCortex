# PR-FIX-EXPERIENCE-A2 Implementation & Verification Report (D5 Narrowed Option A2)

- **Decision / Package:** Owner Decision `D5` (`COG-EXPERIENCE-STEP-DEADLOCK` / `IDEP-P5-5`) — `PR-FIX-EXPERIENCE-A2`
- **Authorization Source:** `bench/evidence/final-owner-decision-freeze-20261206/OWNER_DECISION_FREEZE.md`, `PLANNER_AUTHORIZATION_REQUESTS.md`, `DECISION_DISAGREEMENTS.md`
- **Worktree / Branch:** `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-experience-narrowed-a2` on `fix/core-experience-narrowed-a2`
- **Frozen Base:** Commit `4f3acecd50044920071400003ff80c41af79c88b` / Tree `15fb93cf4ffc67a9e84b4cc9f2c61f57996d91fb`
- **Status:** `READY_FOR_REVIEW` / `SELF_VERIFIED` (independent acceptance review owned by Sol; Neon does not self-approve)
- **Raw Evidence & Sealed Receipt (outside Git):** `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/bench/evidence/pr-fix-experience-a2-20261206/` (`TEST_RECEIPT.json`, `SHA256SUMS`, raw `.log` files)

---

## 1. Narrowed Option A2 Contract Implemented

1. **16 Observed Steps Preserved (`knowledge.MaxExperienceSteps = 16`):**
   - `Store.ExperienceOrigin` (`internal/session/experience.go`) continues recording up to 16 observed steps in `ExperienceTrace.Steps`.
   - Traces with 9–16 observed steps are preserved without truncation, validate cleanly (`ExperienceValidated`), and are explicitly classified as `observation_only` (`exceeds_exact_replay_limit`) rather than causing a runtime deadlock or attempting partial replay.
   - Traces with 17+ steps cap at 16 and set `StepsTruncated = true` (`HasTruncatedSteps() == true`), remaining non-promotable (`ExperienceNeedsEvidence` / `unconfirmed_origin_actions`).
2. **Hard Max 8 Exact Replay Steps (`knowledge.MaxExperienceReplaySteps = 8`):**
   - Never increased above 8; no split-execution bypass; no expansion of tool execution authority.
   - Enforced uniformly across `internal/knowledge`, `internal/toolset` (`apply_experience` `actions.maxItems = 8`), `internal/session` (`BeginExperienceApplication`, `matchExperienceActions`), and `runtime` (`cognitiveAccess.apply`).
3. **One Unified Execution-Eligibility Policy Checked Before Partial Execution:**
   - Single source of truth in `internal/knowledge/experience_eligibility.go`:
     - `ExperienceToolReplayEligible(tool)` (exact 19 builtins mirroring `callback.go:callbackAllowedBuiltins` + foreground `bash` + `mcp__*`).
     - `ExperienceSpecReplayEligible(tool, permission)` (read/write only for `mcp__*`, never `exec`).
     - `ExperienceActionReplayEligible(tool, args)` (rejects ineligible tools, unknown tools, and `bash` with `mode == "background"`).
     - `ExperienceTrace.ExecutionEligibility()` / `Experience.ExecutionEligibility()` (`exact_replay` vs `observation_only` + deterministic reason).
   - Shared across:
     - **Extraction / Store:** `internal/session/experience.go`, `internal/session/experience_actions.go` (`ExperienceOriginExecutionEligibility`, `matchExperienceActions`), `internal/session/cognitive_completion.go` (`BeginExperienceApplication`).
     - **Recall & Adoption:** `runtime/experience.go` (`ExperienceMatch.ExecutionEligibility` / `ExecutionEligibilityReason`, `experienceExecutionEligibility`) and `runtime/experience_reuse.go` (`ExperienceAdoption.ExecutionEligibility` / `ExecutionEligibilityReason`).
     - **Tool Schema / Prompt Surface:** `internal/toolset/cognitive.go` (`recall_experiences`, `adopt_experience`, `apply_experience`, `propose_experience` descriptions and `maxItems: knowledge.MaxExperienceReplaySteps`).
     - **Runtime Pre-Execution Gate:** `runtime/experience_execution.go` (`cognitiveAccess.apply`) validates trace eligibility, action count match, per-action eligibility (`ExperienceActionReplayEligible`), and active run toolset authority (`caller.Tools(ctx)` + `mcpToolReplayPermission` when a workflow is active) **before** `observeExperienceConditions`, **before** `BeginExperienceApplication`, and **before** action 0 executes.
4. **Split `StepsTruncated` vs `ChecksTruncated` + Conservative Legacy `Truncated=true` Read:**
   - `ExperienceTrace` (`internal/knowledge/experience.go`) adds optional `StepsTruncated bool` (`json:"stepsTruncated,omitempty"`) and `ChecksTruncated bool` (`json:"checksTruncated,omitempty"`) alongside legacy `Truncated bool` (`json:"truncated"`).
   - `ExperienceTrace.HasTruncatedSteps()` returns `t.StepsTruncated || t.Truncated`, conservatively treating ambiguous legacy `Truncated=true` records as steps-truncated (non-promotable, non-executable).
   - `Store.ExperienceOrigin` sets `StepsTruncated = true` only on `> 16` steps and `ChecksTruncated = true` only on `> 8` `eval_results`, decoupling check-history overflow from step truncation.
   - `Experience.Validate()` (`internal/knowledge/experience.go`) and `validateExperience` (`runtime/experience.go`) check `HasTruncatedSteps()` instead of raw `Truncated`, so `> 8` checks with `<= 8` eligible steps validate and replay cleanly.
5. **Foreground `bash` Untouched (`internal/agent/callback.go` Unchanged):**
   - `internal/agent/callback.go` was **not modified** (0 lines changed). Explicit authorized foreground `bash` (`mode=""` and `mode="foreground"`) continues executing under normal run policy/hooks/budget while `mode="background"` is rejected at the pre-execution eligibility gate.

---

## 2. Migration `0032` Justification & Compatibility Evidence

### Why Format Bump `0032` Is Required
- `internal/knowledge/graph.go` decodes `cognition_nodes.json` via `decodeStrict` (`DisallowUnknownFields()`), and `internal/session/cognitive_graph.go` translates any decode error into `ErrCognitiveCorrupt`.
- Persisting `stepsTruncated` or `checksTruncated` on a v31 database would cause a format-31 binary to misclassify valid format-32 experience nodes as corrupt (`ErrCognitiveCorrupt`).
- Reserving format-only migration `0032_experience_trace_truncation.sql` (`SELECT 1;`, identical to `0022_proposal_deadline.sql`) bumps `PRAGMA user_version` to `32` so format-31 binaries cleanly refuse with `ErrSchemaTooNew`.

### Actual Schema Version Reference Audit
- Rechecked all references to `31` / `user_version` across the repository:
  - Only `runtime/cognition_posture_lifecycle_test.go:312` hardcoded `version != 31`; updated to `32`.
  - All `internal/migrate` tests dynamically reference `set.Latest()` or `>= 31`.

### Compatibility Matrix Verified (`internal/migrate/experience_trace_truncation_test.go` + `runtime/experience_a2_narrowed_test.go`)
- **v31 -> v32 upgrade with legacy nodes (`truncated: true` and `truncated: false`):** legacy JSON preserved byte-for-byte; `user_version` advances `31 -> 32`.
- **v31 binary opening v32 workspace:** refused cleanly with `ErrSchemaTooNew`.
- **Failed `0032` migration rollback:** broken `0032` SQL leaves `user_version == 31`, schema, and data untouched.
- **v32 -> v31 downgrade when split fields are absent:** succeeds cleanly, data preserved byte-for-byte, reopen at v31 and re-upgrade to v32 succeeds.
- **v32 -> v31 downgrade when `stepsTruncated` or `checksTruncated` exists:** refused by `down/0032_experience_trace_truncation.down.sql` (`experience_trace_truncation_guard`), leaving `user_version == 32` and data unchanged byte-for-byte.
- **Legacy behavioral read:** legacy `"truncated": true` (no split keys) reads conservatively (`HasTruncatedSteps() == true`, stays `needs_evidence`, cannot replay); legacy `"truncated": false` continues to recall (`exact_replay`), adopt, execute, and record `success` feedback.

---

## 3. Before / After Write Set

### Before (Frozen Base)
- Base commit: `4f3acecd50044920071400003ff80c41af79c88b`
- Base tree: `15fb93cf4ffc67a9e84b4cc9f2c61f57996d91fb`
- Working tree: clean (0 modified / 0 untracked files)

### After (Candidate Write Set — All In-Scope)

**Production & Migration Files (11 files):**
- `internal/knowledge/experience_eligibility.go` *(new)* — unified execution-eligibility policy (`MaxExperienceReplaySteps = 8`, tool/spec/action/trace eligibility)
- `internal/knowledge/experience.go` — split `StepsTruncated` / `ChecksTruncated`, `HasTruncatedSteps()`, `Validate()` update
- `internal/session/experience.go` — separate `StepsTruncated` vs `ChecksTruncated` on extraction
- `internal/session/experience_actions.go` — unified eligibility in `matchExperienceActions`, origin argument check in `canonicalOriginAction`, `ExperienceOriginExecutionEligibility`
- `internal/session/cognitive_completion.go` — enforce `knowledge.MaxExperienceReplaySteps` and `ExperienceToolReplayEligible` in `BeginExperienceApplication`
- `internal/toolset/cognitive.go` — pin `maxItems: knowledge.MaxExperienceReplaySteps` (8) and align cognitive tool descriptions with unified policy
- `runtime/experience.go` — `HasTruncatedSteps()` in `validateExperience`, `ExecutionEligibility` / `ExecutionEligibilityReason` on `ExperienceMatch`/`ExperienceAdoption`, `experienceExecutionEligibility` & `mcpToolReplayPermission`
- `runtime/experience_reuse.go` — populate `ExecutionEligibility` / `ExecutionEligibilityReason` on `ExperienceAdoption`
- `runtime/experience_execution.go` — unified pre-execution eligibility gate before `observeExperienceConditions` / `BeginExperienceApplication` / step 0
- `internal/migrate/sql/0032_experience_trace_truncation.sql` *(new)* — format-only v32 bump
- `internal/migrate/sql/down/0032_experience_trace_truncation.down.sql` *(new)* — downgrade guard refusing loss of split truncation fields

**Test & Report Files (8 files):**
- `internal/knowledge/experience_eligibility_test.go` *(new)*
- `internal/migrate/experience_trace_truncation_test.go` *(new)*
- `internal/session/experience_a2_test.go` *(new)*
- `internal/toolset/cognitive_schema_test.go` *(new)*
- `runtime/experience_a2_narrowed_test.go` *(new)*
- `runtime/experience_application_review_test.go` *(intentional spec update — see §4)*
- `runtime/cognition_posture_lifecycle_test.go` *(intentional schema version update — see §4)*
- `docs/reports/pr-fix-experience-a2-20261206.md` *(this report)*

### Verified Untouched Boundaries
- `internal/agent/callback.go`: **0 changes**
- `runtime/context_graph.go` (WP6/16b projections): **0 changes**
- ACI / Provider / HP-P3 / Handoff / Notebook / CR18 / MCP packages: **0 changes**
- `.github/workflows/` and workspace `TODO.md`: **0 changes**

---

## 4. Test Changes Table (`lc-testing` §5)

| File & Test | Change | Spec / Policy Rationale |
|---|---|---|
| `runtime/cognition_posture_lifecycle_test.go` (`TestCognitionPostureOffCleanLifecycle`) | Updated `PRAGMA user_version` assertion from `31` to `32` | Reserved D5 format migration `0032_experience_trace_truncation.sql` bumps latest schema version from 31 to 32 without altering cognition posture. |
| `runtime/experience_application_review_test.go` (`TestReviewExperienceShellMustFinishInForeground/mode_background`) | Updated `mode == "background"` assertion from admitted `"unknown"` receipt to pre-admission refusal (`errors.Is(err, session.ErrNotFound)`), while keeping zero jobs and zero reuse credit assertions (and leaving `mode_""` and `mode_"foreground"` assertions unchanged) | D5 narrowed A2 mandates rejecting ineligible actions (`bash` with `mode="background"`) at the unified eligibility gate **before** admission or partial execution; no application receipt is created for an ineligible request. |

---

## 5. Verification Evidence (Frozen `lc-testing` at `wt/core-lc-testing-v1/.agents/skills/lc-testing`)

- **Toolchain:** `go version go1.26.5 darwin/arm64`, `CGO_ENABLED=1`

### Baseline (`4f3acecd50044920071400003ff80c41af79c88b`, unmodified)
- `env -u GOFLAGS go test -count=1 -timeout=5m ./internal/knowledge ./internal/session ./internal/migrate ./internal/toolset`: **PASS** (`knowledge` 0.466s, `session` 69.171s, `migrate` 23.972s, `toolset` 50.943s)
- `env -u GOFLAGS go test -count=1 -timeout=5m ./runtime -run "Test.*Experience|TestReviewExperience|TestCognitionPosture"`: **PASS** (155.912s)

### Deterministic Red-First Regression (`01_red_first.log`, on unmodified `4f3acecd`)
All 4 targeted A2 defect scenarios failed as expected before production edits:
1. `TestExperienceA2ChecksOverflowDoesNotBlockValidationOrReplay`: `FAIL` — `checks overflow blocked validation: state="needs_evidence" reason="unconfirmed_origin_actions"`
2. `TestExperienceA2IneligibleActionRejectedBeforePartialExecution/background_bash_after_write_no_partial_mutation`: `FAIL` — `step 0 write_file mutated build/step0_bg.txt before ineligible step 1 was rejected`
3. `TestExperienceA2IneligibleActionRejectedBeforePartialExecution/edit_go_after_write_no_partial_mutation`: `FAIL` — `step 0 write_file mutated build/step0_editgo.txt before ineligible edit_go was rejected`
4. `TestExperienceA2IneligibleActionRejectedBeforePartialExecution/policy_disallowed_bash_after_write_no_partial_mutation`: `FAIL` — `step 0 write_file mutated build/step0_pol.txt before policy-disallowed bash was rejected`

### Exact-Candidate Verification (Green)

| Check | Command | Result | Log File |
|---|---|---|---|
| Affected scope | `affected.sh 4f3acecd50044920071400003ff80c41af79c88b` | 18 code/test files; 5 packages; runtime group `Cognitive` only | `00_affected.log` |
| Formatting | `gofmt -l <changed Go files>` | **PASS** (empty output) | — |
| Vet & Build | `env -u GOFLAGS go vet ./...` & `go build ./...` | **PASS** (exit 0) | `10_govet.log`, `11_gobuild.log` |
| Focused A2 + Shell | `go test -v -count=1 ./runtime -run "TestExperienceA2\|TestReviewExperienceShellMustFinishInForeground"` | **PASS** (19.856s, all subtests green) | `03_green_a2_all.log` |
| Affected + Importer Packages (Normal) | `env -u GOFLAGS go test -count=1 -timeout=10m ./internal/knowledge ./internal/session ./internal/migrate ./internal/toolset ./internal/agent ./cmd/lcx-go ./cmd/lcx-experience-demo` | **PASS** (`knowledge` 0.250s, `session` 91.602s, `migrate` 36.060s, `toolset` 62.678s, `agent` 41.279s, `lcx-go` 60.293s) | `04_normal_packages.log` |
| Core Packages (`-race`) | `env -u GOFLAGS go test -race -count=1 -timeout=20m ./internal/knowledge ./internal/session ./internal/migrate ./internal/toolset ./internal/agent ./internal/evaluator` | **PASS** (`knowledge` 1.926s, `session` 94.578s, `migrate` 48.802s, `toolset` 149.248s, `agent` 93.482s, `evaluator` 28.451s) | `05_race_packages.log` |
| Runtime `Cognitive` (Normal) | `runtime-group.sh --run --timeout=20m Cognitive` | **PASS** (584.795s; `pass=361 fail=0 skip=2` pre-existing helper skips) | `06_runtime_cognitive_normal.log` |
| Runtime `Prompt` (Normal) | `runtime-group.sh --run --timeout=10m Prompt` | **PASS** (14.843s; `pass=57 fail=0 skip=1` pre-existing arm skip) | `07_runtime_prompt_normal.log` |
| Runtime `Cognitive` (`-race`) | `runtime-group.sh --run --timeout=25m --race Cognitive` | **PASS** (734.318s; `pass=361 fail=0 skip=2` pre-existing helper skips) | `08_runtime_cognitive_race.log` |
| Runtime `Persistence` (Normal) | `runtime-group.sh --run --timeout=15m Persistence` | **PASS** (17.449s; `pass=69 fail=0 skip=0`) | `09_runtime_persistence_normal.log` |

### Explicitly Not Run (Out of Scope per Authorization)
- Real external model API runs, `LCX_REAL_MODEL`, `-tags realmodel`, TB2, Harbor, ACI, Provider, HP-P3, or Desktop packaging/releases.
- Unrelated `runtime` groups (`Worktree`, `Debugger`, `Eval`, `Hub`, `MCP`, `Process`, `Provider`) outside `affected.sh` impact.
