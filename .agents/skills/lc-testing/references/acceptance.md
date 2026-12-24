# L4: candidate acceptance, baseline integration, release

Load this for: independent acceptance of a Core candidate, integrating a candidate into `main`, a schema-migration release, a version release, or closing Findings. L4 is run on a **frozen SHA in a clean worktree**; it is never the inner loop of development.

Authority boundaries (workspace `AGENTS.md`): the implementer never grants their own independent PASS; whoever raises a Finding owns its fix; tags, releases, merges and pushes need the authorization the task states. L4 authorizes none of them.

## 1. Preconditions

```bash
git -C <review-worktree> rev-parse HEAD          # equals the frozen candidate SHA
git -C <review-worktree> status --porcelain      # empty (ignored files only)
go version; go env CGO_ENABLED GOFLAGS           # cgo=1; GOFLAGS empty or unset with env -u
uptime                                            # record load; no other heavy suite running on the host
```

Choose a new evidence directory for this task (e.g. workspace `bench/evidence/<task>-<date>/` or a local standalone path). Record one receipt per gate: exact command, frozen SHA, environment, start/end, duration, exit and log path. Retain failures; close with `SHA256SUMS`. No prior dated workspace directory is a dependency. Use the candidate SHA, base SHA and checkout explicitly specified and verified for this task.

## 2. Matrix

Run in this order; stop at the first `FAIL`/`TIMEOUT`, diagnose, then decide (fix by the Finding owner → new frozen SHA → rerun the chain from the failed gate's layer, with a reason).

| # | Gate | Command | Notes |
|---|---|---|---|
| A1 | Module integrity | `go mod verify` | |
| A2 | Build / vet | `env -u GOFLAGS go build ./... && env -u GOFLAGS go vet ./...` | |
| A3 | Diff-to-Test plan vs base | `.agents/skills/lc-testing/scripts/affected.sh "$BASE_SHA" "$TARGET_SHA"` from the clean target root (absolute reviewed helper path if the skill is unmerged) + `test-matrix.md` rows | a partial graph requires manual impact review, never an empty plan |
| A4 | Area anchors and probes | the anchors of every touched area; reviewer's own red/green probes via `-overlay` (never committed into the candidate) | probes prove the reviewer's own hypotheses; keep overlay files in evidence |
| A5 | Offline replays (if prompt/cache/usage/window affected) | use the task-provided replay inputs and command; see `prompt-tools-cache.md` §4 | `NOT_RUN(evidence-missing)` when inputs are absent; never PASS |
| A6 | Full module | `scripts/test.sh --timeout=60m --json=full.jsonl` | count with `test-matrix.md` §4 |
| A7 | Race | `scripts/test.sh --race --timeout=90m` with the explicitly chosen package set | derive packages from shared state touched in this target. If filtering by name, confirm the selected tests actually pass; zero matches, all skips and unrelated passes do not satisfy a gate |
| A8 | Release check | `scripts/release-check.sh --mode local --skip-tests` (clean tree) | A1, A2 and A6 already ran the Go checks on this SHA. Do not repeat the suite serially. `--mode release` only for an authorized tagged release |
| A9 | Platform | `COMPILE_ONLY` cross-checks for changed `//go:build linux` packages (`reliability.md` §6) | Linux runtime: `NOT_RUN(platform)` |
| A10 | Cross-repository | if exported Engine API / event JSON / CLI output changed: Desktop backend tests against this exact Core SHA, run in the Desktop repo by its own rules | one side passing is not integration PASS; otherwise `NOT_RUN(out-of-scope)` |
| A11 | Hosted CI | the latest `go-runtime.yml` result for this SHA, if any | separate signal; a hosted failure is investigated from logs, never hidden, never counted as the macOS gate |

Schema-migration releases add: upgrade from every shipped fixture, downgrade refusal/losslessness, close/reopen data preservation (`reliability.md` §1), and a copy of a real (non-secret) development database migrated in a temp dir when one is available.

## 3. Reuse instead of rerun

- Reuse A6/A7 for a later commit only after proving the delta changes no Go build or test inputs. Run the A3 helper against the gated and later SHAs from the clean later tree and review the diff for build flags, embeddings, testdata, direct reads, scripts and environment changes. Record the proof and link the earlier receipts. An incomplete graph or uncertain impact does not justify reuse.
- Unchanged code that passed independently stays passed; re-review the diff since the last PASS plus affected interfaces.
- Historical results are cited with their SHA and date, never counted as fresh runs.

## 4. Findings

Each actionable Finding: ID, severity, owner (= finder), affected SHA/files, trigger and impact, reproducer, root cause, fix commit, red (fails on the unfixed SHA or a faithful overlay) / green (passes on the fix), regression set run, closure status. A different reviewer verifies the closure. P0–P2 cannot remain open at a `READY` verdict; P3 deferrals state the reason.

## 5. Verdict

Report the per-gate status table (`PASS`/`FAIL`/`TIMEOUT`/`BLOCKED`/`NOT_RUN`/`SKIP` with reasons), counts from A6, the race set and its result, Findings with status, known pre-existing failures with base evidence, and what was not covered. Use the task's verdict vocabulary; a verdict is `PASS` only when every required gate is `PASS` and no required item is `NOT_RUN` without an accepted reason.
