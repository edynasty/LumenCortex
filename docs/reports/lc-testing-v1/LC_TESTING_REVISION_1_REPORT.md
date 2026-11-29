# lc-testing V1 Revision-1

Implementation baseline: `95e8dd8df7dafdc4f5602f5c0b04911081bee64a`, branch `feat/lc-testing-v1`. Neon verdict: `REVISE_REQUIRED`. The four original review artifacts matched the sealed SHA-256 manifest. Main and candidate are comparison inputs only.

Scope: repair IR-F01–F08, F10–F11; F09 (Cognitive split) deferred by planner. Keep project discovery, L0–L4, separate BENCH and the three entry points. Do not change Core Runtime, candidate refs or `AGENTS.md`; no model requests or whole Core suites.

**Disposition:** `LC_TESTING_READY_FOR_INDEPENDENT_REVIEW`. The fixes are implementation-verified, not independently closed. `1.0.0-rc2` is not frozen or mandatory. The low-risk Core Dry Run remains a separate T2 gate.

## Finding ledger

Neon owns the original IR findings; this revision supplies the authorized remediation and evidence. The original baseline, triggers, and severities remain in `LC_TESTING_FINDINGS.json` under `bench/evidence/lc-testing-v1-independent-review-20261128/`. The fix revision is the Core commit containing this report; the workspace delivery receipt binds it to the remote SHA.

| Finding | Cause and implemented fix | Evidence for independent re-review |
|---|---|---|
| IR-F01 (P1) | Fail-fast dependency listing hid the plan on partial graphs. Keep both paths on moves and use test-variant metadata to preserve diagnostic output with `GRAPH_INCOMPLETE` and nonzero exit. Read direct production and test imports as individual names, not as one array. | A05–A08, A23; candidate plan lists actual direct importers. |
| IR-F02 (P1) | Quoted Git paths and suffix-only docs detection hid runnable inputs. Use NUL paths, resolve testdata and Go embeds before docs rules, and flag shared schema, CI/scripts and unknown files conservatively. | A09–A14, A18–A19, A25. |
| IR-F03 (P1) | An inline `-run` command substitution could swallow selector failure; mixed invalid groups were ignored. Validate all groups first; use `--run` to gate Go execution and preserve exit status. | R01–R02, X01–X04, X14–X16, D01. |
| IR-F04 (P1) | Regex-only discovery and silent stale rules could produce zero-test successes. Intersect Go AST names with native Go discovery; use the same tags/race setting for discovery and execution and verify JSON target outcomes. Distinguish missing candidate-only rules, stale required rules, native platform exclusions and exact reviewed harness exclusions. | R03/R05, X04–X07, X12–X16; exact-name reconciliation on both trees. |
| IR-F05 (P2) | Current-file-only scans dropped removed behavior; several path families were unmapped. Scan available old, staged and final sides and flag transcript, projection and Cognitive paths. | A03, A20. |
| IR-F06 (P2) | Shared runtime setup and unmapped paths could suggest no coverage. Detect `TestMain`, map known runtime surfaces including `capabilities.go` → Prompt + MCP, and flag unknown surfaces with `RUNTIME_FALLBACK`. | A22 and candidate plan. |
| IR-F07 (P3) | Line regexes matched comments and path spelling affected directory comparison. Parse declarations with Go and normalize paths before package checks. | X06–X10. |
| IR-F08 (P1) | Pre-LT-D1 wording forced a global suite at ordinary handoff. Use affected build/vet and risk-selected tests, broaden on `WIDE`, keep full applicable L4 and BENCH separate. `AGENTS.md` unchanged. | D01, Skill §2 and test matrix. |
| IR-F09 (P3) | **Deferred by planner.** Keep Cognitive intact; prefer file/behavior probes before the broad group. Revisit only if measured iteration cost warrants splitting. | Historical timing retained, no new full runtime run. |
| IR-F10 (P2) | Examples mixed module-relative and workspace-specific paths. Use Core-root commands and task-supplied L4 inputs; call external reviewed helpers by absolute path from the candidate root. | D02 and candidate plan. |
| IR-F11 (P3) | Earlier loader receipt was for a draft. Capture the exact rc2 body and all on-demand resources, plus OMP project discovery and a new manifest. | `lc-list.json`, `lc-show.json`, `lc-resource-probe.log`, `omp-list.json`, `SHA256SUMS`. |

## Executed evidence

Workspace evidence (outside Core Git): `bench/evidence/lc-testing-v1-revision-1-20261129/`. `SHA256SUMS` covers the validation artifacts; publication is recorded separately. macOS arm64, Go 1.26.5, CGO enabled, system Bash 3.2.57, jq 1.8.2, OMP 19.2.1. No new test framework or runtime dependencies.

| Command or check | Observed result | Wall time |
|---|---|---:|
| `/bin/bash .agents/skills/lc-testing/tests/regression.sh <archived-rc1-skill-dir>` | Baseline RED, exit 1, 4 pass / 52 fail. This is a mixed baseline comparison: missing revised interfaces cause some failures; not 52 independent Core defects. | 10.492 s |
| `/bin/bash .agents/skills/lc-testing/tests/regression.sh` | rc2 GREEN, exit 0, 56 pass / 0 fail. Includes explicit fixtures for failures, skips and timeouts, late and absent JSON events, and preserving Go subprocess errors. | 29.404 s |
| `/bin/bash -n` on four shell files; `gofmt -l` and `go vet` on `scripts/test-names.go` | Passed; no formatting or vet findings. | Not separately timed |
| `runtime-group.sh --check` on `b21049c`; `--check --require-candidate` on `7c032ae` | Main: 667 native names, 658 grouped + 9 exact exclusions. Candidate: 696, 687 + 9. Compared exact sets with separate `go test -mod=readonly -timeout=2m -list . ./runtime`; no missing names or overlaps. The original review reported 711 for the candidate; 696 is the observed native list under this run's environment, not a claim about that historical run. | 6.251 / 5.986 s (group checks) |
| `affected.sh b21049c 7c032ae` from the clean candidate with an external helper path | Plan only: `WIDE`, 14 changed packages, 18 direct importer packages, runtime and invariant flags. No candidate acceptance tests executed by this command. | 6.361 s |
| `run-regex.sh --run internal/window/window_test.go`; `runtime-group.sh --run --timeout=2m Provider` on the Skill branch | 7 and 29 top-level test passes respectively; zero top-level fail/skip in these receipts. The pre-candidate cache group rule was diagnosed as absent. | 3.160 / 6.677 s |
| `run-regex.sh --run internal/shell/containment_linux_test.go` on macOS | Expected rejection: `NOT_RUN(platform/build tags)`, nonzero and no test stdout. Not Linux integration evidence. | Not separately timed |
| `go build -mod=readonly ./cmd/lcx-go` (temporary output); `lcx-go skills list/show project`; `omp skill list --json` in an isolated checkout/home | LC listed `agents` / `project` / enabled and returned the byte-identical 16,027-byte body. OMP listed it as `agents:project`. No global installation and no model execution. | 6.34 s combined |
| `go test -count=1 -timeout=10s -overlay <overlay> -run '^TestRevisionSkillResources$' -v ./internal/skills` | Trusted-project snapshot and 11 resources byte-identical through the existing registry/reader, no truncation. Overlay kept outside Git. | 0.874 s |

## Boundaries and next gate

- No changes to Core production, CI, Desktop, `AGENTS.md`, main or candidate. No full Core/race suites, Linux hosted checks, real provider/model requests, model A/B, or TB2 in Revision-1. The original six scenario traces and main macOS suite remain historical evidence, not fresh acceptance of rc2 or `7c032ae`.
- **Before final Core candidate acceptance:** LT-G1 and LT-G4 are open **P1 coverage gaps**, not confirmed production defects. LT-G1 needs a deterministic regression for post-cancel reaping of a TERM-ignoring group member when the shell exits. LT-G4 needs a deterministic assertion that `Start` is never called after pre-cancellation; marker absence alone is inconclusive. See the original validation S5 probes and `references/reliability.md` §3. Do not implement these in this Skill revision. LT-G2/LT-G3 unchanged.
- Next: a non-implementer rechecks the fixes and affected cases (not an unchanged full audit), then run the low-risk Core Dry Run offline and obtain the planner's freeze decision. If the candidate's historical inventory difference matters to review, compare the exact native name sets and build environment before drawing a coverage conclusion.
