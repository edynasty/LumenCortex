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
- Desktop enforces `DT-08`: communicate with Core exclusively via the externally managed `lcx-go` UDS daemon, maintaining `0 coreCalls` across all Wails bindings.
- Lifecycle, persistence, recovery, and concurrency changes: every exit path must reach an explicit terminal state, preserve cancellation semantics, and define crash/restart behavior explicitly; incomplete runs must never recover as succeeded. Prove with regression tests.
- **Display-Thought & Model-Context Isolation**: Only user-visible reasoning text or summaries from accepted answers may be written to the dedicated SQLite display column `session_messages.reasoning_text` (`reasoning.persist` defaults to `true`), strictly for user history inspection and ACP `session/load` display under source retraction fences. Never persist hidden reasoning, scratchpads, `Echo` payloads, signatures, encrypted reasoning items, or failed/discarded attempts. Persisted display thoughts must never enter subsequent model requests, task state, compaction, subagent handoffs, execution replay, or recovery inputs. Any change touching persistence, context projection, or recovery paths must test this boundary.
- Harness-first: confine Provider-specific quirks within adapter boundaries; never bend general state, recovery, or orchestration semantics around a single model.
- Never persist plaintext secrets for convenience; never silently change public contracts; never weaken assertions just to make tests pass.

## Implementation Discipline

- Read the relevant code and tests before editing; make the smallest complete change that fixes the root cause.
- No speculative abstractions, no side-by-side legacy/new implementations, and no opportunistic scope creep from future milestones.
- **Document Critical Formulas**: Whenever adding or modifying formulas governing context budgets, watermarks, quota splits, scoring/ranking, calibration, or cost accounting, record the closed-form equations, symbol definitions, units (upstream BPE tokens vs. calibrated local estimator units), and boundary/fallback cases in the governing ADR and the canonical Layer 3 reference docs (both `.md` and `.zh-CN.md`) in the same change, mapped directly to the Go function names.
- Add regression tests (including failure paths) for behavioral changes. Report only verifications actually run, and explicitly state anything unverified.

## Verification & Build (Apple Silicon)

```bash
scripts/test.sh                                   # Full suite; supports --race, --json=FILE, and package paths
CGO_ENABLED=1 go vet ./... && CGO_ENABLED=1 go build ./...
```

- Run affected packages during iteration; run the full gate above before completion. For Desktop verification commands, see `desktop/AGENTS.md`.
- Always run the full `./runtime` package (including `./...`) via `scripts/test.sh` rather than raw `go test`: `./runtime` contains 1,100+ tests (~22 min serially vs. ~10s compile time), and the script shards execution across processes while verifying every test produces exactly one result.
- Run full and `-race` gates once on the final commit. Start independent review concurrently with the full gate; if review leads to further code changes, stop the running gate first and test only affected packages until fixes are complete.
- Always compile and test SQLite paths with `CGO_ENABLED=1`; do not mix non-standard `GOTOOLCHAIN` or `GOFLAGS` settings (which fragment the Go build cache).
- Bound `-race` concurrency (e.g. `-p 4`). Remove `/tmp/lcx-*` temporary artifacts immediately after use.
- When local RepoWiki hooks do not need regeneration: `RWIKI_HOOK_ACTIVE=1 git commit ...`.

## CI

| Workflow | Trigger | Responsibility |
|---|---|---|
| `go-runtime.yml` | push/PR to `main` (ignores docs-only / `bench/`) | Root module test, vet, build, Linux shell ownership `-race`; Windows process checks manual-only |
| `desktop-ci.yml` | `desktop/`, Host/runtime paths, `go.*` (excludes `*.md`-only) | Frontend, visual-qa, backend (against real `lcx-go`), macOS universal build |
| `release.yml` | tag `vX.Y.Z` | Runs `scripts/release-check.sh --mode release` and publishes Core |
| `desktop-release.yml` | tag `desktop/vX.Y.Z` | Ad-hoc signs Universal bundle and publishes Desktop |

## Release Order

Tags and Releases require explicit Owner authorization; never move or recreate existing tags.

1. **Core**: Align version with the numeric part of `runtime.GoRuntimePreviewVersion`; run `scripts/release-check.sh --mode local` -> commit -> tag `vX.Y.Z` -> `--mode release` -> push tag.
2. **Desktop Pin**: Confirm the Core tag is published; in `desktop/`, run `go mod edit -dropreplace=github.com/edynasty/LumenCortex`, pin `require` to the exact `vX.Y.Z` (no pseudo-version), run `scripts/bump-version.sh X.Y.Z`, and commit.
3. **Desktop Tag**: Tag `desktop/vX.Y.Z` on the pinned commit and push.
4. **Restore Dev State**: Re-add `replace ... => ../` on the next commit. `scripts/verify-core-dev-pin.sh` accepts both dev-replace and release-pinned states (stable `vX.Y.Z` == `productVersion` with matching tag present in this repo), allowing the pinned commit to be pushed standalone.

See [desktop/docs/release-process.md](desktop/docs/release-process.md) for full details.
