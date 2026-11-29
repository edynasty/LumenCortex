# CORE-REQ-02 (read): independent review — 2026-11-28

## Scope

- Commit under review: `ec2cbe2` on `feat/core-req-02-host-file-read` (base Core `main` `b21049c`).
- Files: `runtime/workspace_file.go`, `runtime/workspace_file_test.go`, `internal/toolset/host_read.go`,
  `internal/toolset/host_read_test.go`, `internal/toolset/host_read_unix_test.go`,
  `internal/toolset/guard_test.go`, `internal/editing/doc.go`, ADR-0016 D5 amendment,
  `docs/reports/core-req-02-host-file-read-20261128.md`.
- Affected interfaces read in full: `toolset.resolve` / `guard` / `protectedByName` / `entries` /
  `openRead` / `denyIfProtected` (`path.go`), `verifyOpenedDescriptor` and `Set.Open` (`editing.go`),
  `toolset.New` (how a real `Set` derives `workspace` / `realWorkspace`), `readFile` (`files.go`),
  `ReadArtifact` (`artifacts.go`), `runtime.agentWorkspace` / `validateManagedWorktreePath`,
  `stateLocation.protected`, the run toolset's `Protected: e.protected` (`agent.go`),
  `editing.Engine.FileRevision`, and the Desktop consumer's error mapping
  (`desktop-2.0-ide-editor/docs/desktop-2.0/module-3-ide/DESIGN.md` §2.5).
- Not in scope: host writes (not authorised), Desktop code, unrelated Core code.
- Reviewer worktree / branch: `wt/core-req-02-review`, `review/core-req-02-host-file-read`. Nothing pushed, tagged
  or merged; the implementer's worktree was not written.
- Reviewer model: `local-anthropic/combo/claude-opus-5-5` (Claude, run as the OMP review subagent; no further subagents used).

## Method

1. Read the diff `b21049c..ec2cbe2` and every guard function it calls, plus their existing callers.
2. Checked each review-focus question against the code (below), and reproduced anything suspected with a test
   or an `go test -overlay` mutant (the reviewed source on disk untouched).
3. Mutation probe of each guard step in `ReadHostFile`: a step whose removal no test notices is a test-quality
   finding.

## Review-focus answers

1. **Reach outside the checkout / into state.** `ReadHostFile` builds a `Set` with exactly the fields
   `resolve`, `guard`, `openRead`, `denyIfProtected` and `verifyOpenedDescriptor` read (`workspace`,
   `realWorkspace`, `protected`), derived the same way `toolset.New` derives them (`filepath.Abs` then
   `EvalSymlinks`). Lexical `..`/absolute escape, symlink escape (file and directory link), protected state by
   lower-cased name and by directory/file identity (hard link, case-folded spelling), and a swap between
   resolve and open (to a symlink out, to a hard link or symlink to state) are all refused; tests cover each,
   including the folded-spelling and swap cases through the shared `guard_test.go` matrix. Session read uses
   `agentWorkspace` (worktree confined to the managed worktree root, `*WorktreeMissingError` when gone) and the
   same `e.protected` the session's run toolset gets, so the host sees exactly what the session's file tools
   see; the main read cannot see the worktree and the worktree read cannot reach the main checkout (tested).
   No finding.
2. **Same guard, `DecodeDoc` preserved.** No copied guard logic; the only additions are a pre-open `Stat`
   and a bounded read. `Shape` is equivalent to the old rule: old EOL was `crlf` iff some `\n` in the body is
   preceded by `\r`, i.e. the body contains `\r\n`; the BOM bytes `EF BB BF` contain neither byte, so
   `bytes.Contains(raw, "\r\n")` gives the same answer. Confirmed by a throwaway property test (overlay, not
   committed): 200 000 random inputs over `{\r, \n, a, EF, BB, BF, NUL}` with and without a BOM — old rule,
   `Shape` and new `DecodeDoc` agree on BOM/EOL and `Encode()` round-trips. No finding.
3. **Revision / binary / size / cancellation / special files.** `Revision = editing.RevOf(raw)` over the whole
   raw bytes — the same function `read_file`'s `rev`, `FileRevision` and edit events use. Binary = NUL or
   invalid UTF-8 (documented choice; Content/BOM/EOL empty). Over-limit is refused at `Stat` and again on the
   bytes read, never cut. Cancellation is checked on entry (a ≤ 4 MiB local read). A static FIFO/dir/socket is
   refused before open. Two of these re-checks had no test — F01, F02.
4. **Error classification.** `fs.ErrNotExist`, `ErrFileTooLarge`, `ErrNotRegularFile`, `ErrProtectedPath`
   (wrapped with `%w`, so `errors.Is` works through `resolve`), `*WorktreeMissingError`. Escape refusals
   ("path escapes workspace[ through symlink]") have no sentinel; the Desktop design maps everything else to
   the generic `error` class with the message shown, so this is a deliberate consumer contract, not a defect
   (observation O1).
5. **Test quality.** Every guard step except two has a test that fails without it (verified for the two below
   by mutation; the other steps are covered by the tests named in the implementer's report and the shared
   guard matrix). The implementer's red check "cut instead of refuse → `TestHostReadRefusesAFileOverTheLimit…`
   FAIL" only holds if the pre-open size check is removed as well: with it in place that test cannot reach the
   post-read check (F01).

## Findings

| ID | Sev | Trigger | Impact | Reproducer | Root cause | Fix | Red / green | Fix commit | Status |
|---|---|---|---|---|---|---|---|---|---|
| CR02-IR-F01 | P3 | Remove or weaken the post-read `len(raw) > MaxFileBytes` refusal in `ReadHostFile` (e.g. cut to the limit) | A regression that silently truncates a file grown between `Stat` and read would ship: the host would show, and a later host write would base on, a cut file. No defect in `ec2cbe2` itself | `TestHostReadRefusesAFileThatGrowsPastTheLimitAfterItsStat` (`testHookBeforeOpen` appends 1 byte to a file of exactly 4 MiB after the `Stat`) | Only the `Stat`-time size check was tested; the existing over-limit test is always stopped there | Add the test | Mutant "cut" (overlay replaces the refusal with `raw = raw[:MaxFileBytes]`): full `./internal/toolset/` with the `ec2cbe2` tests **ok** (mutant survives); new test **FAIL** (`4194304 bytes, <nil>, want ErrFileTooLarge`). Unmutated `ec2cbe2` code: new test **PASS** | `b428518` | Closed (fixed) |
| CR02-IR-F02 | P3 | Remove the post-open `!opened.Mode().IsRegular()` check | A path swapped for a directory after the `Stat` would surface as a raw `read …: is a directory` error instead of `ErrNotRegularFile`, so the Desktop adapter could not classify it as `not_regular`. No defect in `ec2cbe2` itself | `TestHostReadRefusesAFileSwappedForADirectoryAfterItsStat` (hook replaces the file with a directory before open; `verifyOpenedDescriptor` passes because it is the same directory) | The descriptor-level type check had no test; the static directory test is stopped by the pre-open `Stat` | Add the test | Mutant "noopenreg" (overlay deletes the check): full `./internal/toolset/` with the `ec2cbe2` tests **ok** (survives); new test **FAIL** (`read …/victim.txt: is a directory, want ErrNotRegularFile`). Unmutated code: **PASS** | `b428518` | Closed (fixed) |

No P0/P1/P2 finding. No production-code change was needed.

### Recorded, not findings

- **R1 (accepted residual, recorded by the implementer):** a regular file swapped for a FIFO between the
  pre-open `Stat` and `os.Open` blocks that read, as it blocks `read_file`, because both use `openRead`
  (`os.Open`). Not re-raised: it needs a concurrent local writer racing a sub-millisecond window on the
  user's own single-user machine (workspace AGENTS.md, evidence-based safety); closing it means changing the
  shared `openRead` for every file tool (`O_NONBLOCK`, per-platform), outside this change's scope. Reviewer
  did not re-run a reproduction of R1.
- **O1:** escape refusals have no exported sentinel. The consumer contract (Desktop IDE DESIGN §2.5) shows
  them as generic `error` with the message; revisit trigger: a host needing a distinct "outside checkout"
  state.

## Commands actually run (macOS arm64, `go1.26.5 darwin/arm64`, in `wt/core-req-02-review`)

| Command | Result |
|---|---|
| `go build ./... && go vet ./...` at `ec2cbe2` | no output, exit 0 |
| `go test -count=1 ./internal/toolset/ ./internal/editing/` at `ec2cbe2` | ok (34.4 s), ok (8.3 s) |
| `go test -count=1 -overlay <cut\|noopenreg>.json -run 'HostRead\|FileToolsRefuseEveryRouteToState\|OrdinaryWorkspaceFiles\|PathSwappedAfterResolve\|FoldedSpelling' ./internal/toolset/` | ok, ok (both mutants survive) |
| `go test -count=1 -overlay <cut\|noopenreg>-orig.json ./internal/toolset/` (mutant + the `ec2cbe2` test file) | ok (30.1 s), ok (30.1 s) — both survive the full package |
| `go test -count=1 -overlay <cut\|noopenreg>.json -run WorkspaceFile ./runtime/` | ok, ok — runtime tests do not catch them either |
| `go test -count=1 -overlay shape.json -run TestReviewShapeMatchesOldDecodeDoc -v ./internal/editing/` (throwaway, not committed) | PASS |
| `go test -count=1 -v -run '<F01>\|<F02>' ./internal/toolset/` unmutated / `cut` / `noopenreg` | PASS+PASS / F01 FAIL / F02 FAIL |
| `go build ./... && go vet ./...` at `b428518` | no output, exit 0 |
| `go test -count=1 ./internal/toolset/ ./internal/editing/` at `b428518` | ok (30.4 s), ok (5.6 s) |
| `go test -count=1 -timeout 35m -run 'WorkspaceFile\|Editing\|Edit' ./runtime/` at `b428518` | ok (6.2 s) |

The full `./runtime/` package was not run: no runtime code changed in this review (only a toolset test file).

## Verdict

**PASSED WITH FIXES** — `ec2cbe2`'s production code has no finding; two P3 test gaps (F01, F02) are closed by
test-only commit `b428518`. The implementer's report overstates one red check (F01); this report replaces that
claim. Per workspace rule, F01/F02 themselves need a reviewer other than this one to verify closure.
