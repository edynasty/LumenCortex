# LumenCortex Repository & Workspace Rules

This monorepo lives at `/Users/tangxingpeng/IdeaProjects/me/LumenCortex` and contains two Go modules: the repository root is **Core** (coding-agent harness and runtime), and `desktop/` is the **Wails desktop application** (see [desktop/AGENTS.md](desktop/AGENTS.md)).

## Directory Topology

| Path | Purpose |
|---|---|
| `.` (repository root) | Sole active Git monorepo (`edynasty/LumenCortex`): root Go module (Core) + `desktop/` Go submodule. The legacy `LumenCortex-Desktop` repository is archived read-only on GitHub |
| `desktop/` | Wails + React/TypeScript desktop submodule (`replace github.com/edynasty/LumenCortex => ../` during development) |
| `wt/` | Gitignored ephemeral task worktrees; empty at rest |
| `releases/` | Gitignored archived offline release bundles |
| `_archive/` | Gitignored read-only cold archive. Do not scan, `grep`/`find`, or modify unless the user explicitly asks to inspect a path inside it |
| `.omp/config.yml` | Project-level OMP role routing overrides (active when present; unspecified roles inherit global settings). Do not create, modify, or delete unless requested by the user |

## Module Boundaries

| Module | Path | Constraints |
|---|---|---|
| `github.com/edynasty/LumenCortex` | Repository root | `go 1.25.0`, pure Go; legacy Node Core was removed and must never return. **Must never depend on `desktop/`** |
| `github.com/edynasty/LumenCortex/desktop` | `desktop/` | Keep `replace github.com/edynasty/LumenCortex => ../` during development |

- Global `GOWORK=off`; never introduce `go.work`.
- Root `./...` excludes `desktop/`; validate the two modules independently.
- Core owns: execution lifecycle, tool orchestration, persistence and migrations, recovery and concurrency semantics, context construction, Provider abstractions, evaluation evidence, worktree services, and public contracts. Desktop presentation logic never belongs in Core.

## Git, Worktree & Branch Hygiene

- Create task worktrees exclusively under `wt/<task-slug>`. Never create `.worktrees/` or nested clones.
- **Clean up on merge**: Once a feature branch or `wt/<task-slug>` is merged into `main` or abandoned, run `git worktree remove --force`, `git worktree prune`, `git branch -d`, and delete any temporary remote branch during task closeout. At rest, `wt/` is empty and only `main` remains.
- Verify all intended changes are in `main` before deleting a branch (use `-D` only after confirming a squash merge left no unmerged commits). Archive abandoned unmerged commits under `refs/archive/...` before deleting the branch.
- `refs/archive/*` are recoverable historical anchors and must never be pruned. Never delete any Git tag.
- **Commit implies push**: Authorization to commit includes pushing the matching remote branch unless the user requests a local-only commit. If a push is rejected, stop and report—never force-push or bypass branch protections.
- Check active branch, `HEAD`, and working tree status before starting; preserve pre-existing user changes and stage only task-owned files.
- Terminate only exact PIDs or Job IDs owned by the current task; never run `pkill` or `killall`.

## Runtime & Contract Invariants

- `hostapi` is the single source of truth for Host contracts. Never mutate frozen `hostapi/schema/host-api-v1*.json` files in place; evolve capabilities through additive minor versions with matching wire fixtures and contract tests.
- Desktop enforces `DT-08`: communicate with Core exclusively via the externally managed `lcx` UDS daemon, maintaining `0 coreCalls` across all Wails bindings.
- Lifecycle, persistence, recovery, and concurrency changes: every exit path must reach an explicit terminal state, preserve cancellation semantics, and define crash/restart behavior explicitly; incomplete runs must never recover as succeeded. Prove with regression tests.
- **Display-Thought & Model-Context Isolation**: Only user-visible reasoning text or summaries from accepted answers may be written to the dedicated SQLite display column `session_messages.reasoning_text` (`reasoning.persist` defaults to `true`), strictly for user history inspection and ACP `session/load` display under source retraction fences. Never persist hidden reasoning, scratchpads, `Echo` payloads, signatures, encrypted reasoning items, or failed/discarded attempts. Persisted display thoughts must never enter subsequent model requests, task state, compaction, subagent handoffs, execution replay, or recovery inputs. Any change touching persistence, context projection, or recovery paths must test this boundary.
- Harness-first: confine Provider-specific quirks within adapter boundaries; never bend general state, recovery, or orchestration semantics around a single model.
- Never persist plaintext secrets for convenience; never silently change public contracts; never weaken assertions just to make tests pass.

## Implementation Discipline

- Read the relevant code and tests before editing; make the smallest complete change that fixes the root cause.
- No speculative abstractions, no side-by-side legacy/new implementations, and no opportunistic scope creep from future milestones.
- **Document Critical Formulas**: Whenever adding or modifying formulas governing context budgets, watermarks, quota splits, scoring/ranking, calibration, or cost accounting, record the closed-form equations, symbol definitions, units (upstream BPE tokens vs. calibrated local estimator units), and boundary/fallback cases in the governing ADR and the canonical Layer 3 reference docs (both `.md` and `.zh-CN.md`) in the same change, mapped directly to the Go function names.
- Add regression tests (including failure paths) for behavioral changes. Report only verifications actually run, and explicitly state anything unverified.

## Subagent Dispatch & Lightweight Review

**Orchestrate from the primary agent and delegate to native specialists only when it protects primary context or saves wall-clock time.** Handle straightforward inspections, tightly coupled sequential edits, and final integration directly. Always verify the specialist roles and tool schemas actually exposed by the active harness runtime before invoking; never invent agent names.

- `explore` / `scout`: Cross-module read-only discovery, historical commit comparison, and repository-wide reference searches. Return concise file/line anchors and conclusions rather than dumping raw output.
- `worker` / `sonic` / `task`: Mechanical batch updates or parallel slices with strictly disjoint file ownership. Never allow concurrent writers on the same file.
- `reviewer` / `security-reviewer` / `architect`: Non-trivial logic changes, contract or database migrations, architectural shifts, and security/credential boundaries. Run a **single** independent incremental review pass on `git diff` once tests pass; close confirmed P0–P2 defects within the same task (reproduce -> root cause -> fix -> regression test).
- Implementer self-checks do not substitute for independent review. Report the actual model identity of any subagent executed; if no independent review ran, state so plainly.
- Subagents reuse the active worktree by default; **never autonomously spawn and leave behind stray worktrees**.
- Skip multi-model multi-round panels and `SHA256SUMS`-sealed audit directories during routine iteration.
- When the user explicitly requests a formal audit/review deliverable, write one Markdown report to `docs/reviews/` (containing zero secrets or hidden reasoning); report routine incremental reviews inline in the conversation.

## Owner Principles

### Shortest Safe Path on Mainline

- Define the next observable milestone and minimum acceptance criteria first. Treat an issue as a blocker only when a failing command, concrete counterexample, or hard dependency proves it blocks the milestone—or when there is concrete risk of security exposure, data loss, unauthorized spend, or corrupted results.
- Score non-blockers once with `Score = 8V + 5R + 4T + 3E` (each 0–5: `V` milestone value, `R` risk reduction, `T` time sensitivity, `E` ease): execute `80–100` only if in scope without delaying mainline; log `50–79` as P2; defer `0–49`.
- Proportion security controls to the actual environment and concrete evidence; do not add approval gates, key hierarchies, or extra services for hypothetical threats.
- Do only what is required for the requested task and its correctness; a backlog is not an execution order.
- Broad changes performed via CodeBridge (multi-file implementations, architectural rewrites, live environment reconfigurations) require explicit user authorization.

### Benchmarks & Spend

- Reuse existing working Sub2API credentials and routes; never mint, rotate, request dedicated keys, modify quotas/permissions, or print/commit secrets. Lack of a dedicated key is not a blocker.
- Run paid benchmarks only when explicitly authorized by the Owner, with bounded task sets, concurrency, timeouts, and stop conditions.
- Report Reward/pass rate alongside total tokens, active wall time, and actual spend (upstream billing is authoritative; catalog prices are reference-only; never double-count cached tokens); record missing figures as `UNKNOWN`. Never rewrite historical billing ledgers or raw rewards.

## Core verification: choose by failure radius

From this module root, `export GOWORK=off CGO_ENABLED=1 GOFLAGS=`. Keep the normal toolchain, shared `GOCACHE`, tags and build flags stable across edits and worktrees. Never clear caches to measure a change. Use package-list mode (`go test ./pkg`, not bare `go test`); omit `-count=1` except for deliberate fresh evidence, external state or flake reproduction. `-run` saves execution, not a changed package's compile/link. Check for `(cached)` or diagnose a small repeat with `GODEBUG=gocachetest=1`.

Choose the smallest row that covers the **behavior and its consumers**, not the diff size. Higher risks override lower ones. Check that the intended tests actually ran; a skip or no matches is not evidence.

| Change | Minimum evidence on the final change |
|---|---|
| Docs only / local wording, prompt or pure function | Check docs or shell syntax as applicable. For executable changes select actual cases, e.g. `go test ./internal/agent -run '^TestSystemPromptFollowsTheRunPurpose$'`, including affected projections, boundaries and direct callers. Escalate permission or model-context changes. |
| Cross-package contracts, tool routing, provider or fixture behavior | Run directly modified packages (`scripts/test.sh --direct`) or affected non-runtime packages (`scripts/test.sh --affected --no-runtime`), plus targeted `--runtime-run='^Test(DomainA|DomainB)'` when `./runtime` is affected. For Host changes include `go test ./hostapi` and affected wire/consumer tests. Run `go vet ./...` and `go build ./...` for full compile-graph verification. |
| Persistence/migrations, recovery, trust, reasoning isolation, locks, shared state or process ownership | Run affected packages **without `-short`**, including real SQLite/reopen, failure, cancellation, isolation and OS-specific cases. Exercise concurrency and ownership in **one** bounded `-race` pass (`scripts/test.sh --race --affected --runtime-run='^Test(RelevantPrefix)'` or `go test -race -p 3 ./internal/session`); `-race` already runs all functional assertions, so never pair a full non-race sweep with a duplicate `--race` sweep over the same scope. |
| Unbounded engine-wide rewrites or release candidate | Once at final sign-off: a single `scripts/test.sh --race` pass (or `scripts/release-check.sh` for releases), `go vet ./...`, `go build ./...`. Do not run unfiltered `scripts/test.sh` + `scripts/test.sh --race` back-to-back on localized or domain-scoped tasks. CI and release checks below remain mandatory on their triggers. |

- Full `./runtime` (1,300+ top-level tests, including `./...`) **always** goes through `scripts/test.sh`, never serial `go test`. `scripts/test.sh` runs ordinary packages at full `--jobs` width in Wave 1 (warming `GOCACHE`) and dedicates all `--jobs` shards to `runtime.test` in Wave 2. For localized slices that transitively pull in `./runtime`, prefer cacheable `go test ./runtime -run '...'` or `scripts/test.sh --affected --runtime-run='^Test(AutoEffort|AutoJudge)'` (runs non-runtime affected packages in full while filtering only `./runtime`). Both `--run` and `--runtime-run` match top-level Go names only, reject an empty runtime selection and account for exactly one terminal event per selected test. Use native `go test -run 'TestName/subcase'` for subtests.
- Never overlap a background gate with another gate or raw Go tests in the same checkout. Subagents (`worker`, `task`, `reviewer`) must run only narrow single-package `go test ./pkg -run '^TestX$'` checks and never invoke repo-wide `scripts/test.sh` or `desktop/scripts/test.sh`. Both runners share a lock (Python 3); use `--wait-lock` to queue, `--no-lock` only in isolated runner tests.
- Use `scripts/test.sh --direct [base-ref]` for changed packages and explicit fixture owners, or `scripts/test.sh --affected [base-ref]` to include consumers. Both include dirty/untracked files plus optional `base...HEAD`; put the ref immediately after the mode. Build wiring and root script/config changes select all Core packages. Add `--no-runtime` to exclude runtime, or `--runtime-run=REGEXP` to filter only runtime, not `--run` as well. Incremental selection does not add runtime if unaffected; an empty incremental set skips. Explicit packages with `--runtime-run` must include runtime.
- `desktop/scripts/test.sh --affected [base-ref]` skips the private daemon build and Go suites for unrelated changes. Invalid refs or dependency errors fail the gate; see `desktop/AGENTS.md` for contract paths.
- `--affected`, `--direct`, `--cached`, `--short`, `--run` and `--runtime-run` reuse ordinary test results unless `--uncached`; changed external fixtures and runtime shards always execute. `--race` defaults to at most 2–4 jobs by RAM; explicit `--jobs=N` wins. Retain events with `--json=FILE`; test runner changes with `bash scripts/test-runner_test.sh`.
- After review, retest fixes and their consumers. Reuse unaffected evidence; repeat broad gates only if the risk expands or the change invalidates that gate. Report commands, scope, skips and unverified platforms. Validate Desktop independently per `desktop/AGENTS.md` when affected. Remove task-owned `/tmp/lcx-*` artifacts immediately after use.
- Extend the behavior's existing tests, not a new file per fix. Keep pure checks free of Engine/Git/DDL; share only immutable fixtures, never live databases or working trees. Keep real integration tests for the invariants above.
- When local RepoWiki hooks do not need regeneration: `RWIKI_HOOK_ACTIVE=1 git commit ...`.

## CI

| Workflow | Trigger | Responsibility |
|---|---|---|
| `go-runtime.yml` | `impact.yml` selects Core inputs (not Desktop, docs-only or `bench/`; includes embedded schemas and presets) | Root module test, vet, build, Linux shell ownership `-race`; Windows process checks manual-only |
| `desktop-ci.yml` | `impact.yml` selects Desktop and all Core inputs; frontend-only changes skip backend tests | Frontend, visual-qa, backend (against real `lcx`), macOS universal build |
| `release.yml` | tag `vX.Y.Z` | Runs `scripts/release-check.sh --mode release` and publishes Core |
| `desktop-release.yml` | tag `desktop/vX.Y.Z` | Ad-hoc signs Universal bundle and publishes Desktop |

## Release Order

Tags, GitHub Releases, and formal version publications require explicit Owner authorization and are never implied by commit authorization; never move or recreate existing tags.

1. **Core**: Align version with the numeric part of `runtime.GoRuntimePreviewVersion`; run `scripts/release-check.sh --mode local` -> commit -> tag `vX.Y.Z` -> `--mode release` -> push tag.
2. **Desktop Pin**: Confirm the Core tag is published; in `desktop/`, run `go mod edit -dropreplace=github.com/edynasty/LumenCortex`, pin `require` to the exact `vX.Y.Z` (no pseudo-version), run `scripts/bump-version.sh X.Y.Z`, and commit.
3. **Desktop Tag**: Tag `desktop/vX.Y.Z` on the pinned commit and push.
4. **Restore Dev State**: Re-add `replace ... => ../` on the next commit. `scripts/verify-core-dev-pin.sh` accepts both dev-replace and release-pinned states (stable `vX.Y.Z` == `productVersion` with matching tag present in this repo), allowing the pinned commit to be pushed standalone.

See [desktop/docs/release-process.md](desktop/docs/release-process.md) for full details.
