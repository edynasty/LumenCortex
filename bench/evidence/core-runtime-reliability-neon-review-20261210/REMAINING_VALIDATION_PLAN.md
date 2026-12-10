# Minimum Remaining Validation Plan (Post-Targeted Independent Review)

**Candidate Source Commit:** `058e1e2b41952e8f30125f30654cc619685c6c09` (tree `6832c9749dfe884750802074cc08fbb92be0c06e`)  
**Current Neon Targeted Verdict:** `CORE_RUNTIME_NEON_TARGETED_INDEPENDENT_PASS`  
**Current Runtime Full Gate Status:** `HOLD` (`RUNTIME_REGRESSION_UNRESOLVED`)

---

## 1. Minimum Remaining Implementation Work

**None (`0` lines of production or test code required).**  
`058e1e2b` cleanly resolves the child stop-checkpoint ownership/retention/attribution defect, preserves O07/O08/D5/CR19 invariants, passes 10/10 unmodified retention Race and 5/5 independent mutation kills, and leaves zero confirmed production or regression-test defects.

---

## 2. Explicit Sol / Owner Decisions Required Before Next Execution Step

1. **Procedural Clearance for CR19 Test Inclusion:**  
   Authorize the acceptance runner (local darwin shell or Hosted CI) to run unmodified **unfiltered** `go test ./runtime` including `TestCR19ScopeClosure_NeonAdversarialProbesRefusedPreEffect`, recording the adjudicated finding that lines `415-512` of `runtime/dt04_cr19_safety_scope_closure_test.go` exercise safe in-process `t.TempDir()` fixtures (`renameCalls == 0`, pre-effect refusal) rather than live exploit replay.
2. **Execution Venue Sequencing:**  
   Choose whether to run the unfiltered `./runtime` Normal (`75m`) and Race (`90m`) acceptance gates locally on Darwin first, or directly via Hosted CI (or both as required by full admission rules) prior to scheduling HP2 (`604db799`) integration and downstream full-repo/Linux/Windows qualification.

---

## 3. Minimum Remaining Validation Commands (Shortest Path to Runtime Gate Closure)

Execute from a clean read-only checkout/export of exact immutable commit `058e1e2b41952e8f30125f30654cc619685c6c09` with `CGO_ENABLED=1` and zero `-run` filters:

```bash
# 1. Full Unfiltered Runtime Normal Gate (provisional ceiling: 75m)
CGO_ENABLED=1 go test -json -count=1 -timeout=75m ./runtime > runtime_full_normal.jsonl

# 2. Full Unfiltered Runtime Race Gate (provisional ceiling: 90m)
CGO_ENABLED=1 go test -json -race -count=1 -timeout=90m ./runtime > runtime_full_race.jsonl
```

### Pass Criteria for Closing `RUNTIME_REGRESSION_UNRESOLVED`
- Zero unfiltered package failures (`Action == "fail"` absent; exit code `0` in both Normal and Race).
- Zero Go data race warnings (`WARNING: DATA RACE` count == `0`).
- Zero omitted or filtered tests (`Test*` execution covers all runnable tests, including all `TestCR19*` tests; only inherent opt-in helper/build-gated skips explicitly allowed by existing suite design).
- Archived raw `-json` logs + SHA-256 manifest + independent receipt verification.

### Budget Contingency (If `75m` or `90m` Expires Before Completion)
- Because `75.9%` (`735/969`) of `./runtime` tests were never reached in historical `224.jsonl`/`234.jsonl`, `75m`/`90m` are reasonable initial ceilings (~1.5x–1.66x over naive linear projection), **not guaranteed sufficient durations**.
- If either run times out, parse the captured `-json` stream immediately to distinguish:
  1. **True single-test hang/deadlock/race** (panic goroutine dump shows blocked locks/channels or leaked subprocesses) -> investigate and remediate the newly exposed blocker cleanly.
  2. **Clean sequential budget exhaustion** (last test just started at deadline, 0 overlaps, runnable goroutine) -> recompute exact total from the now-measured per-test elapsed sum across all completed clusters, rerun once with measured headroom (`>= 1.25x` measured total), and optionally file a non-blocking test-runtime profiling follow-up. Never split or filter tests to claim an unfiltered gate PASS.

---

## 4. Downstream Gates Explicitly Preserved on HOLD

Even after full `./runtime` Normal and Race close, the following remain separately gated until independently executed and approved:
- Full-repository Normal & Race (`./...`)
- Hosted CI (`NOT_RUN`)
- Native Linux & Native Windows validation (`NOT_RUN`)
- HP2 integration against anchor `604db79988d06eabe055a69958cd40dfa9d00e5a` (`NOT_INTEGRATED`)
- Deployment admission (`D5_F4_R2_DEPLOYMENT_ADMISSION_BLOCKED`)
- Main merge, tags, and releases (`NOT_AUTHORIZED`)
