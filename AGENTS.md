# LumenCortex Repository Rules

This monorepo contains two Go modules: the repository root is **Core** (coding-agent harness and runtime), and `desktop/` is the **Wails desktop application** (see [desktop/AGENTS.md](desktop/AGENTS.md)). When working inside the outer LumenCortex workspace, also follow `../AGENTS.md`.

## Module Boundaries

| Module | Path | Constraints |
|---|---|---|
| `github.com/edynasty/LumenCortex` | Repository root | `go 1.25.0`, pure Go; legacy Node Core was removed and must never return. **Must never depend on `desktop/`** |
| `github.com/edynasty/LumenCortex/desktop` | `desktop/` | Keep `replace github.com/edynasty/LumenCortex => ../` during development |

- Global `GOWORK=off`; never introduce `go.work`.
- Root `./...` excludes `desktop/`; validate the two modules independently.
- Core owns: execution lifecycle, tool orchestration, persistence and migrations, recovery and concurrency semantics, context construction, Provider abstractions, evaluation evidence, worktree services, and public contracts. Desktop presentation logic never belongs in Core.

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

## Core verification: choose by failure radius

From this module root, `export GOWORK=off CGO_ENABLED=1 GOFLAGS=`. Keep the normal toolchain, shared `GOCACHE`, tags and build flags stable across edits and worktrees. Never clear caches to measure a change. Use package-list mode (`go test ./pkg`, not bare `go test`); omit `-count=1` except for deliberate fresh evidence, external state or flake reproduction. `-run` saves execution, not a changed package's compile/link. Check for `(cached)` or diagnose a small repeat with `GODEBUG=gocachetest=1`.

Choose the smallest row that covers the **behavior and its consumers**, not the diff size. Higher risks override lower ones. Check that the intended tests actually ran; a skip or no matches is not evidence.

| Change | Minimum evidence on the final change |
|---|---|
| Docs only / local wording, prompt or pure function | Check docs or shell syntax as applicable. For executable changes select actual cases, e.g. `go test ./internal/agent -run '^TestSystemPromptFollowsTheRunPurpose$'`, including affected projections, boundaries and direct callers. Escalate permission or model-context changes. |
| Cross-package contracts, tool routing, provider or fixture behavior | Run affected packages and consumers, e.g. `go test -short ./internal/agent ./internal/session`, plus relevant **non-short** integration cases. For Host changes include `go test ./hostapi` and affected wire/consumer tests. Run scoped vet/build for changed production packages or binaries. `-short` only skips explicit opt-outs; it does not make all of runtime fast. |
| Persistence/migrations, recovery, trust, reasoning isolation, locks, shared state or process ownership | Run the affected suites **without `-short`**, including real SQLite/reopen, failure, cancellation, isolation and OS-specific cases as applicable. Exercise concurrency and ownership with `go test -race -p 4 ./internal/session` or e.g. `scripts/test.sh --race --run='^TestConcurrentPublishSubscribeAndStats$' ./runtime` on the relevant paths. Expand to the full gate if the impact cannot be bounded. |
| Unbounded changes, shared runtime changes or release candidate | Once at final sign-off: fresh `scripts/test.sh` and `scripts/test.sh --race`, `go vet ./...`, `go build ./...`. CI and release checks below remain mandatory on their triggers. |

- Full `./runtime` (including `./...`) **always** goes through `scripts/test.sh`, never serial `go test`. For a few cases prefer cacheable `go test ./runtime -run '...'`; for many, use `scripts/test.sh --run='^Test(AutoEffort|AutoJudge)' ./runtime`. The latter matches top-level Go names only, rejects an empty runtime selection and accounts for exactly one terminal event per selected test. Use native `go test -run 'TestName/subcase'` for subtests.
- Never overlap a background gate with another gate or raw Go tests in the same checkout. Both runners share a lock (Python 3); use `--wait-lock` to queue, `--no-lock` only in isolated runner tests.
- During slices and review fixes use `scripts/test.sh --affected [base-ref]` (dirty/untracked plus optional `base...HEAD`, including consumers) and `desktop/scripts/test.sh` (one shared `LCX_WAVE0_DAEMON`). Build wiring changes select all Core packages.
- `--affected`, `--cached`, `--short` and `--run` reuse ordinary test results unless `--uncached`; changed external fixtures in `--affected` and runtime shards always execute. `--race` defaults to at most 2–4 jobs by RAM; explicit `--jobs=N` wins. Retain events with `--json=FILE`; test runner changes with `bash scripts/test-runner_test.sh`.
- After review, retest fixes and their consumers. Reuse unaffected evidence; repeat broad gates only if the risk expands or the change invalidates that gate. Report commands, scope, skips and unverified platforms. Validate Desktop independently per `desktop/AGENTS.md` when affected. Remove task-owned `/tmp/lcx-*` artifacts immediately after use.
- Extend the behavior's existing tests, not a new file per fix. Keep pure checks free of Engine/Git/DDL; share only immutable fixtures, never live databases or working trees. Keep real integration tests for the invariants above.
- When local RepoWiki hooks do not need regeneration: `RWIKI_HOOK_ACTIVE=1 git commit ...`.

## CI

| Workflow | Trigger | Responsibility |
|---|---|---|
| `go-runtime.yml` | push/PR to `main` (ignores docs-only / `bench/`) | Root module test, vet, build, Linux shell ownership `-race`; Windows process checks manual-only |
| `desktop-ci.yml` | `desktop/`, Host/runtime paths, `go.*` (excludes `*.md`-only) | Frontend, visual-qa, backend (against real `lcx`), macOS universal build |
| `release.yml` | tag `vX.Y.Z` | Runs `scripts/release-check.sh --mode release` and publishes Core |
| `desktop-release.yml` | tag `desktop/vX.Y.Z` | Ad-hoc signs Universal bundle and publishes Desktop |

## Release Order

Tags and Releases require explicit Owner authorization; never move or recreate existing tags.

1. **Core**: Align version with the numeric part of `runtime.GoRuntimePreviewVersion`; run `scripts/release-check.sh --mode local` -> commit -> tag `vX.Y.Z` -> `--mode release` -> push tag.
2. **Desktop Pin**: Confirm the Core tag is published; in `desktop/`, run `go mod edit -dropreplace=github.com/edynasty/LumenCortex`, pin `require` to the exact `vX.Y.Z` (no pseudo-version), run `scripts/bump-version.sh X.Y.Z`, and commit.
3. **Desktop Tag**: Tag `desktop/vX.Y.Z` on the pinned commit and push.
4. **Restore Dev State**: Re-add `replace ... => ../` on the next commit. `scripts/verify-core-dev-pin.sh` accepts both dev-replace and release-pinned states (stable `vX.Y.Z` == `productVersion` with matching tag present in this repo), allowing the pinned commit to be pushed standalone.

See [desktop/docs/release-process.md](desktop/docs/release-process.md) for full details.
