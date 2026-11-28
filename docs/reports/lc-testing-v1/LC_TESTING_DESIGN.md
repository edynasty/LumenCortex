# lc-testing V1 — design

Branch `feat/lc-testing-v1` (from `main` `b21049c`). Skill: `.agents/skills/lc-testing/`, version `1.0.0-rc2` (Revision-1, not frozen).
See [Revision-1 report](LC_TESTING_REVISION_1_REPORT.md) for current implementation and independent-review status; [coverage](LC_TESTING_COVERAGE_MATRIX.md) and [validation](LC_TESTING_VALIDATION.md) retain initial scenario evidence.

## 1. What existed before this work (GATE-1)

| Item | Verified state (2026-11-28) | Used how |
|---|---|---|
| `.agents/skills/` in Core | `.agents/` existed and was empty on `main`; `git log --all -- '.agents/**'` returns nothing — no branch ever committed a skill | new skill placed here (ADR-0015 project root, see §4) |
| CORE-REQ-02 | `feat/core-req-02-host-file-read` (`6180347`, 5 ahead, unmerged) and `review/…` (`bf266aa`): host read of one checkout file (`ReadWorkspaceFile`). No skill, test-policy or `.agents` file in its diff | unrelated to lc-testing; not reused, not touched |
| Opus `lc-testing` candidate | archived V0 draft: main Skill and two references; five named resources had not been written | inherited layered selection, red-first, status vocabulary, Go/SQLite/runtime rules and timeout facts; folded release into L4 |
| Test-scope guidance | the historical Core `AGENTS.md` text listed a full suite after focused tests | planner resolved cadence in LT-D1 (§5); no `AGENTS.md` edit |
| Test seams | scripted providers (`internal/agent/loop_test.go`, `runtime/agent_test.go`, `runtime/agents_test.go`), `runtime/testutil_test.go` `TestMain` private HOME + 64-model catalog, `fakeAnthropic` `httptest` SSE, crash helper processes, `testHook*` globals, migration fixtures | named per area in the references; no new fake |
| CI | `go-runtime.yml`: `go test ./...` on ubuntu, no `-timeout`, `-race`, `-count=1`, path filter or `timeout-minutes`. `ci.yml`/`harness-ci.yml` are Node legacy | unchanged (E1 owns CI); hosted state recorded (LT-G2) |
| Historical candidate `7c032ae` vs `main` | `main` is an ancestor; 45 commits. Adds receipt-notes, cache-accounting/fallback, run-posture and V2 prompt-contract tests | examples marked candidate-only; task inputs determine the actual SHA. See the Revision-1 regression inventory for both named trees |

## 2. Mature harness practice (research)

Sources: released source and docs of OMP `v19.2.1`, OpenCode `v1.18.32`, Codex `rust-v0.172.0`, public `claude-code` repo (`main`), cloned in `wt/fable-architecture-challenge-20261126-external/` (`CLONES.tsv`). Inventories by three read-only scout agents, kept with file:line anchors in workspace `bench/evidence/lc-testing-v1-20261128/research/` (outside Git); conclusions below were spot-checked, not all re-read. Labels: **REL** released code/tests, **DOC** official docs in the repo, **COMM** community, **INF** inference. Claude Code's product is closed: only its plugin/mod test runner and CHANGELOG are public.

| Mechanism | Mature harness practice | LC today | Adopt? | Why |
|---|---|---|---|---|
| Fake provider | Codex: wiremock SSE + recorded requests (REL); OpenCode: local SSE server DSL with reset/hang/429 (REL); OMP: in-process `mock` model, no HTTP (REL) | both kinds exist: scripted in-process providers and `fakeAnthropic` `httptest` SSE | reuse, name the seam per test | parity already; a new fake would duplicate |
| Agent-loop tests | mount turn sequence → drive turn → assert next request body (Codex REL, OpenCode REL) | same pattern with `scriptedProvider.seen` | reuse | — |
| Tool contract | registry duplicate rejection + schema normalization + sent-tools assertions (Codex, OMP REL); per-tool JSON-schema snapshot (OpenCode REL) | schema validity, digest, catalog agreement tests; **no tool-order test** | adopt "add an order test when order logic changes" | gap is narrow; no snapshot infra needed |
| Prompt regression | clause/structure asserts, no prompt snapshot (OMP REL, Claude mods DOC); normalized whole-request snapshots (Codex REL) | `TestSystemPromptFollowsTheRunPurpose` clause pattern; default rules unpinned (EVO-07) | adopt clause lists; not snapshots | byte goldens of the prompt churn on every edit; clauses pin behavior |
| Prompt-cache prefix | Codex `prompt_caching.rs` asserts prefix identity across requests (REL); OMP capturing-fetch marker positions (REL) | candidate receipt-projection + cache tests; offline 103-request replay outside the repo | adopt the 4-step offline prefix check | offline, free, already half present |
| Fault injection | SSE truncation, 5xx/429 + retry-after, WS close taxonomy, SIGKILL (Codex, OpenCode, OMP REL) | `httptest` error cases, crash helpers, `testHook*`, migration `os.Exit` hooks | reuse; list per area | — |
| Concurrency | barriers/gates, no sleeps; no race detector (Codex, OMP) | Go `-race` available but **not in CI**; `*_race_test.go` patterns | adopt `-race` at L3 for affected packages | Go has it for free |
| Flake policy | OMP nextest `retries = 0` ("a flaky test is a bug"); Codex `retries = 1` | no retries anywhere; `final_gates.sh` never reruns | keep no-retry; one recorded targeted rerun | matches existing discipline |
| Timeouts | per-test + per-chunk watchdog + job limits (OMP, Codex) | only `go test -timeout` per package; `runtime` ~11 min serial | per-package budgets from measurements | Go has no per-test timeout flag |
| Minimal scope | Codex crate selection (DOC); OpenCode forbids root runs (REL); Claude Code `verify` skill (DOC, CHANGELOG) | ordinary delivery needs tests appropriate to impact | layered selection; full regression for wide impact; L4 for candidate/release | the historical full suite is ~11 min |
| Fast vs full CI | path filters + small PR gate + post-merge full shards (Codex, OMP REL) | one unfiltered job | **not now** (E1, Linux CI deferred) | out of scope this round |
| Bench isolation | `#[ignore]`/`manual`/env opt-in for live and bench (Codex, OMP REL) | real-model tests env-gated (`LCX_REAL_MODEL`, `realmodel` tag) | keep; skill forbids setting them | already isolated |

Not adopted: bucketed runners, test sharding, snapshot frameworks, nightly jobs — they solve CI scale LC does not have yet, and need CI work the plan assigns to E1.

## 3. Design

- **Form:** one repository skill, progressive loading. `SKILL.md` (≈150 lines) holds the loop, layers, risk table, non-optional invariants, integrity rules, result vocabulary and report format. Five references load only when the plan needs them (`SKILL.md` §10): `test-matrix.md`, `prompt-tools-cache.md`, `context-cognitive.md`, `reliability.md`, `acceptance.md`.
- **Layers:** L0 Preflight, L1 Focused (default), L2 Package/Integration, L3 Reliability, L4 Candidate/Release; BENCH separate and never implied. The Opus candidate's L5 is folded into L4 (one acceptance matrix in `acceptance.md`).
- **Selection:** risk table by change type (`SKILL.md` §3) and path table (`test-matrix.md` §2). Never below the row for the invariants touched; escalation needs a reason.
- **`runtime`:** historical main had 667 top-level tests, 634 s. Use the 12 file-based groups when they cover the impact; run the whole package for shared helpers, unbounded impact or L4, not every delivery.
- **Helpers:** Bash 3.2+, Git, Go, jq. From the Core root, `.agents/skills/lc-testing/scripts/affected.sh` plans from Git and Go metadata; `runtime-group.sh` validates groups and reconciles `--check` with native discovery; `run-regex.sh` uses Go's parser for declaration names and Go discovery for the actual build. Use the scripts' `--run` mode for JSON-backed file/group execution.
- **Evidence:** `-count=1`, explicit `-timeout`, JSON selected-test outcomes and exit codes. Discovery is not execution; zero matches, all skips, unrelated passes and failures never satisfy a target gate.
- **Red proof without old checkouts:** `go test -overlay` swaps the pre-fix file or a one-line mutant; build failures are not red; surviving mutants are coverage gaps.

## 4. Discovery and loading

ADR-0015 / `internal/skills/registry.go` `DefaultRoots`: project roots are `<workspace>/.lumencortex/skills` (writable), `<workspace>/.agents/skills`, `<workspace>/.claude/skills`. OMP's `agents` provider reads `.agent(s)/skills` (OMP docs `skills.md`). `.agents/skills/lc-testing/` is therefore found by LumenCortex itself and by OMP without a new loader or a copy. Verified with `lcx-go skills list project` / `skills show project lc-testing` in a throwaway HOME (`LC_TESTING_VALIDATION.md` §2). Nothing was installed globally.

## 5. Planner decisions and deliberate limits

| ID | Item | Decision | Owner |
|---|---|---|---|
| LT-D1 | Test cadence | Decided: minimal sufficient iteration; ordinary delivery uses impact/risk-required L1/L2/L3 with affected build/vet; high risk adds reliability/regression; full applicable L4 for candidate/release. `WIDE` is a full-regression escalation; BENCH is separately authorized and accepted. Never skip affected safety/data/permission invariants. `AGENTS.md` unchanged. | planner |
| LT-D2 | Mandatory entry (`T2-07`) | after freeze, Core `AGENTS.md` points to the skill in one line; not done here (user-owned unstaged `AGENTS.md` edit in the main checkout) | planner |

Not implemented here (owned by later stages): CI timeouts/race/path filters and fast/full split (E1, EVO-01/EV-07/EV-08); committed replay data (EVO-03); fixing `TestDowngradeEveryBoundary`'s 30 s lock wait (E1); default-prompt clause tests (EVO-07); Linux runtime gates (deferred).

## 6. Gaps found while validating (not fixed: Core test/production code is out of this task's scope)

| ID | Sev | Finding | Evidence | Next owner action |
|---|---|---|---|---|
| LT-G1 | P1 | Missing deterministic coverage for cancellation reaping a TERM-ignoring group member; not a confirmed production defect | S5b probe red on overlay and green on main | commit a deterministic regression before final Core candidate acceptance |
| LT-G2 | P2 | Linux fixture publishes with `os.Link` then unlinks its temporary name; Core can observe link count 2 and correctly refuse the update | hosted run `45318690704`; Neon review §9 traces the fixture and production guard | retain hard-link protection; use deterministic fixture synchronization or atomic publication without a transient second link. Linux Sandbox CI remains deferred |
| LT-G3 | P2 | No assertion on order of actual provider-visible tool definitions and their cache prefix/digest; a test sorts observed names first | Neon review §9; `internal/agent/stepspecs_test.go` | add ordered wire/digest regression to Prompt/Tools/Cache acceptance |
| LT-G4 | P1 | Removing the pre-start cancellation guard survived 50 targeted mutant runs; marker absence does not prove `Start` wasn't called | S5a, Neon review §9 | assert non-start directly using a deterministic seam before final Core candidate acceptance; no confirmed production defect |

## 7. For the independent reviewer

1. Do group inventory and selected execution reject omissions, stale rules and false success?
2. Do risk rows preserve the mandatory invariants in `SKILL.md` §4?
3. Does ordinary delivery follow the settled LT-D1 cadence?
4. Does the partial graph and conservative fallback correctly handle deleted, moved and embedded inputs?
5. Validation is offline structural plus real test runs; no model-in-the-loop A/B was performed (`LC_TESTING_VALIDATION.md` §1).
