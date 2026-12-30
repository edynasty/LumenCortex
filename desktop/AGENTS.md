# LumenCortex Desktop Rules

`desktop/` is a standalone Go submodule (Wails + React/TypeScript). Shared repository rules (contracts, display-thought isolation, implementation discipline, release order) live in [../AGENTS.md](../AGENTS.md).

Read the relevant reference before editing: [Architecture](docs/architecture.md), [Frontend Standard](docs/frontend-development-standard.md), [AI Development Standard](docs/ai-development-standard.md); for Provider or model configuration changes, inspect [schema](docs/lumencortex.schema.json).

## Architecture Boundary

```text
React/TS UI → frontend/src/lib/bridge.ts → Wails App (thin adapter) → internal/backend → UDS → lcx (Core)
```

- `DT-08`: Pure externally managed daemon architecture with `0 coreCalls`. In-process imports may only call the stateless `config` validation/rule functions listed under `coreRules` in `host_allowlist_test.go`.
- Core owns runtime behavior; the frontend must not re-implement runtime logic, invent unbacked capabilities, or introduce a second source of truth for sessions, Providers, or configuration.
- Propagate cancellation all the way to I/O; long-running operations must never block Wails callbacks.

## Go File Organization

Keep the root package organized by domain. `app.go` is the composition entry point alongside 9 domain files:

`app_agents_hub.go`, `app_config_daemon.go`, `app_context_inspector.go`, `app_debug_lsp.go`, `app_events.go`, `app_extensions.go`, `app_notebooks_eval.go`, `app_sessions.go`, `app_terminal.go`

And 7 domain test files:

`app_agents_hub_test.go`, `app_inspector_events_test.go`, `app_lifecycle_test.go`, `app_sessions_worktree_test.go`, `app_terminal_test.go`, `app_test.go`, `host_ipc_scenarios_test.go`

Fold new code into the matching domain file. **Strictly forbid** ticket- or round-named fragment files (`app_w4_*.go`, `app_subwp*.go`, `r6_*.go`, etc.).

## Binding Gates

- In the classification `switch` of `host_allowlist_test.go`, the `desktopModule` branch must precede `coreModule` (the Desktop module path shares the Core module prefix; reversing them misclassifies internal Desktop calls as Core calls).
- Three baselines live under `docs/desktop-2.0/host-integration/`: `direct-allowlist.json`, `wails-binding-baseline.json`, and `frontend-call-map.json`.
- Binding or frontend RPC changes must pass `TestHostDirectAllowlist`, `TestHostBaseline*`, `TestBridge*`, and `TestWireTypes*` with updated baselines when intentional. Recompute the allowlist with `-update-host-allowlist` and manually audit the diff.
- Every new Wails API requires: Go implementation, typed `bridge.ts` method, TypeScript types (`frontend/src/types.ts` or domain type module), and backend tests for non-trivial behavior.

## Local Integration & Verification

```bash
# Repository root: intermediate slices and review fixes
export GOWORK=off CGO_ENABLED=1 GOFLAGS=
scripts/test.sh --affected --runtime-run='^Test(RelevantDomain)'  # or --direct / --no-runtime
desktop/scripts/test.sh --affected  # skips when no Desktop Go/contract or ./cmd/lcx prod dependency changed
(cd desktop && go vet ./...)

# desktop/frontend/ (run only when desktop/frontend/ or Wails RPC bindings changed)
npx tsc --noEmit && npx vitest run --changed  # full `npx vitest run` at frontend sign-off
```

- Never overlap a background gate with another gate or raw Go checks; subagents must run only narrow single-package `go test` selectors and never invoke repo-wide test scripts. Use `--wait-lock` to queue for the shared checkout lock. When another session owns unrelated dirty files in the main checkout, run sign-off gates in a clean `wt/<task-slug>` worktree.
- `desktop/scripts/test.sh [--race] [--jobs=N] [--run=REGEXP] [--affected [base-ref]] [package ...]` builds `./cmd/lcx` once, exports `LCX_WAVE0_DAEMON` and removes the binary on exit. Desktop-relative packages default to `./internal/backend .`. A positive `--jobs=N` overrides the normal CPU limit (up to 4) or race limit (up to 4, capped by RAM on macOS).
- `--affected` combines staged, unstaged and untracked paths with optional `base...HEAD`. Desktop Go, daemon production dependencies, embedded inputs, schemas, Host baselines, `bridge.ts`, `types.ts`, `src/lib/*.json` and the native menu trigger the gate even in mixed diffs. Ordinary frontend edits or documentation alone skip it; selection errors fail, never skip.
- At sign-off run a single `desktop/scripts/test.sh --race --affected [base-ref]` pass (or `desktop/scripts/test.sh --race` when Desktop Go changed); `-race` already runs all functional assertions, so do not run plain + `--race` back-to-back. For Core runtime changes follow the bounded `--runtime-run` vs unbounded sign-off matrix in [../AGENTS.md](../AGENTS.md).
- Frozen client acceptance tests in `internal/hostipc` require running `scripts/wave0/freeze-ipc.sh` first (see `desktop-ci.yml`).
- Run `scripts/build-macos.sh` for packaging changes; verify UI changes against a live rendered interface.
- The CI frontend job also runs `npm audit --audit-level=high`; run it locally whenever dependencies change.

## UI Conventions

- Default UI copy is Simplified Chinese (keeping English optional), concise and free of internal jargon; keep copy centralized.
- Icons: Lucide React exclusively. Colors, spacing, radii, typography, and elevation: design tokens exclusively.
- Support viewport widths of 1440 / 1180 / 820 / 560 px.
- Long-lived collections must be bounded, paginated, or virtualized.
- Never place plaintext API keys in `localStorage`, persisted UI state, SQLite, logs, or screenshots; reference secrets via `{env:NAME}` or `{secret:NAME}`. Identify models as `provider/model` and use model selectors rather than raw endpoint/key inputs in everyday views.

## Versioning & Packaging

- `info.productVersion` in `wails.json` is the single version source of truth; update it exclusively via `scripts/bump-version.sh`.
- Keep both `--version` and `--self-check` CLI flags working (required by bundle verification and release gates).
- `build/bin` is Wails scratch output; local builds belong in `build/local`, release artifacts in `build/releases`. Builds are currently ad-hoc signed and unnotarized—never claim notarization.
