# CORE-REQ-02 (read): host read of one checkout file — 2026-11-28

## Scope and authority

- **Owner decision 2026-11-28 (option A):** implement the host *read* of workspace files on a Core feature branch; no release, no tag, no change to Core `main`. Host *writes* (CAS / WriteLease commit, create, rename, delete) need a separate authorisation and are not part of this work.
- Branch `feat/core-req-02-host-file-read`, worktree `wt/core-req-02-host-file-read`, based on Core `main` `b21049c`.
- Consumer: LumenCortex Desktop 2.0's IDE editor (Desktop decision `LC-D15`, branch `feat/desktop-2.0-harness`, built against this commit through `scripts/with-local-core.sh`). The requirement text is Desktop `docs/desktop-2.0/LC_DESKTOP_ARCHITECTURE_REVISIONS.md` §"向 Core 提出的接口需求（CORE-REQ-02）"; Core chooses the final shape.

Status: **design + implementation on the branch; independent review pending.**

## Security frame (workspace rule: three lines)

1. Environment: local single-user desktop; the host shows the user files of a checkout the user already owns. The trust boundary that matters is Core's own: the file tools must not reach LumenCortex state (ADR-0016) or leave the checkout.
2. Evidence of impact: without a Core read, Desktop would either read files itself (a second copy of the path guard, Desktop rule violation) or show nothing. A read that bypasses the guard would let the IDE open the session database, locks or files outside the checkout through a symlink.
3. Minimum action: reuse the file tools' existing guard unchanged; add no new policy, permission or service.

## Design

### Public API (`runtime`)

```go
type WorkspaceFile struct {
	Path     string `json:"path"`     // checkout-relative, forward slashes
	Revision string `json:"revision"` // editing.RevOf(raw): read_file's rev, edit.committed's oldRev/newRev
	Size     int64  `json:"size"`     // bytes on disk, BOM included
	Binary   bool   `json:"binary"`   // NUL byte or invalid UTF-8: Content, BOM and EOL are empty
	Content  string `json:"content"`  // the text without a leading UTF-8 BOM; line endings as on disk
	BOM      bool   `json:"bom"`
	EOL      string `json:"eol"`      // "crlf" when any line ends with CRLF, else "lf" (DecodeDoc's rule)
}

func (e *Engine) ReadWorkspaceFile(ctx context.Context, path string) (WorkspaceFile, error)
func (e *Engine) SessionReadWorkspaceFile(ctx context.Context, sessionID, path string) (WorkspaceFile, error)

var ErrFileTooLarge   = toolset.ErrFileTooLarge   // over editing.MaxFileBytes (4 MiB)
var ErrNotRegularFile = toolset.ErrNotRegularFile // a directory, FIFO, socket or device
var ErrProtectedPath  = toolset.ErrProtectedPath  // LumenCortex state (ADR-0016)
```

- The pair follows the existing `ListDir` / `SessionListDir` convention: the session variant reads the session's checkout (the workspace for a local session, its worktree for an isolated one, through `agentWorkspace`; a missing worktree is the existing `*WorktreeMissingError`). A missing file is `errors.Is(err, fs.ErrNotExist)`.
- Exported sentinels let the host classify a refusal without matching message text (the gap recorded as Desktop Harness finding `HB-02` for the debugger).

### Guard: the file tools' own, not a copy

`toolset.ReadHostFile(ctx, workspace, protected, path)` builds a guard-only `Set` (workspace, resolved workspace, protected state; no tool catalog, shell or editing engine) and runs:

1. `resolve(path, false)` — lexical confinement, symlink escape through `EvalSymlinks`, protected state by name and by directory identity (ADR-0016).
2. `os.Stat` before opening: a directory, FIFO, socket or device is refused as `ErrNotRegularFile` without opening it (opening a FIFO for reading blocks until a writer appears); a file over 4 MiB is refused as `ErrFileTooLarge` without reading it.
3. `openRead` — protected state on the open descriptor (hard link, alias, path swapped after resolve).
4. `verifyOpenedDescriptor` — the descriptor is still the file the path resolves to inside the workspace (the swap check the editing host already uses).
5. Read at most `MaxFileBytes + 1`; growth past the limit between stat and read is `ErrFileTooLarge`.

Symlinks: a link whose target stays inside the checkout is read, as `read_file` reads it; one that leaves is refused. Hard links are allowed unless the inode is protected state — unlike eval artifact import (`safefs.OpenRegular` refuses any multiply-linked inode), because hard-linked source trees (pnpm stores, `cp -l`) are legitimate files in an editor and the descriptor identity check already refuses a hard link to state.

### What the read does not do

- It is not an agent read: it does not register a read snapshot (`RegisterRead`), publish an event, take a worktree lease or depend on the agent tool policy (the host is the user).
- It does not write, create, rename, delete, watch or overlay unsaved buffers for LSP (`CORE-REQ-06`).

### Text classification

`Binary` when the bytes contain NUL or are not valid UTF-8; the host then shows a binary notice. Otherwise `Content` is the text with a leading UTF-8 BOM removed (reported as `BOM`) and line endings unchanged; `EOL` and `BOM` come from `editing.Shape`, which `DecodeDoc` now uses too, so the host and the edit engine agree on both. `Revision` is always over the raw bytes, BOM included.

## Changes

| File | Change |
|---|---|
| `internal/editing/doc.go` | `Shape(raw) (bom, eol)`; `DecodeDoc` uses it |
| `internal/toolset/host_read.go` | `ReadHostFile`, `ErrFileTooLarge`, `ErrNotRegularFile` |
| `runtime/workspace_file.go` | `WorkspaceFile`, the two engine methods, the three sentinels |
| `docs/adr/0016-…md` | D5: the host read runs the same guard |
| `internal/toolset/guard_test.go` | the host read joins every existing route-to-state case (absolute, relative, `..`, hard link, symlink to file / directory, chain, legacy and external trees), the ordinary-files case (incl. a hard link between ordinary files) and the path-swapped-after-resolve case |
| `internal/toolset/host_read_test.go`, `host_read_unix_test.go` | returned path; checkout boundary (absolute, `..`, link out, directory link out, link inside read); swap to a link out after resolve; directory and missing; FIFO refused without blocking; 4 MiB boundary (at limit read, one byte over refused, not cut); cancellation |
| `runtime/workspace_file_test.go` | text shape (LF, BOM + CRLF, mixed, empty) equal to `FileRevision` and `DecodeDoc`; binary (NUL, invalid UTF-8) without content; refusals (missing, directory, too large, `..`, legacy state file → `ErrProtectedPath`, project configuration beside it is read); session checkout (local session reads the workspace, worktree session reads its worktree, main read does not see it, absolute path into the main checkout refused, removed worktree → `*WorktreeMissingError`) |

## Verification

Run on macOS arm64, Go 1.26.5, in `wt/core-req-02-host-file-read`.

| Command | Result |
|---|---|
| `go test -count=1 -run 'HostRead\|FileToolsRefuseEveryRouteToState\|OrdinaryWorkspaceFiles\|PathSwappedAfterResolve' ./internal/toolset/` | ok |
| `go test -count=1 -run WorkspaceFile ./runtime/`; `go test -count=1 ./internal/editing/` | ok; ok |
| Red checks through `go test -overlay` (a mutated copy of the implementation, the worktree untouched) | no descriptor re-verify → `TestHostReadRefusesAFileSwappedOutOfTheCheckout` FAIL; no protected check on the descriptor → `TestPathSwappedAfterResolveIsRefused` FAIL; no pre-open regular check → `TestHostReadRefusesAFIFOWithoutBlocking` FAIL (blocks); cut instead of refuse (the pre-open size check and the post-read check both changed) → `TestHostReadRefusesAFileOverTheLimitRatherThanCuttingIt` FAIL; runtime: no engine protection → `TestReadWorkspaceFileRefusals` FAIL; session reads the main workspace → `TestSessionReadWorkspaceFileReadsTheSessionsCheckout` FAIL; BOM kept → `TestReadWorkspaceFileReportsTextShapeAndTheEditingRevision` FAIL. **Correction from the independent review:** the post-read size check alone and the post-open regular check had no test that failed without them (`CR02-IR-F01`, `CR02-IR-F02`); see below |
| `go build ./...`, `go vet ./...` | no output |
| `go test -count=1 ./...` (default 10-minute timeout) | `runtime` **timed out at 600 s** (the output filter kept only the tail, so the other packages' lines of this run are not recorded; they were rerun below). The package needs ~13.5 min on this machine (812.7 s recorded in `bench/evidence/.../macos-arm64-test-full.log` for an earlier candidate); the Core convention is `-timeout 35m` |
| `go test -count=1 -timeout 35m $(go list ./... \| grep -v /runtime$)` | exit 0, 42 packages ok |
| `go test -count=1 -timeout 35m ./runtime/` | `ok github.com/edynasty/LumenCortex/runtime 785.985s` |

Residual, accepted: a regular file swapped for a FIFO between the pre-open `Stat` and the open would block that read, as it would block `read_file` (both open with `os.Open`). Local single-user scope; the swap needs a concurrent local writer.

## Independent review

`CoreReq02Review` (model `local-anthropic/combo/claude-opus-5-5`), [core-req-02-independent-review-20261128.md](core-req-02-independent-review-20261128.md): **PASSED WITH FIXES**. No defect in the production code of `ec2cbe2`. Two P3 test gaps, closed by the reviewer with tests only (`4031609` here, cherry-picked from `b428518` on `review/core-req-02-host-file-read`):

| ID | Gap | Test |
|---|---|---|
| CR02-IR-F01 | Removing the post-read `len(raw) > MaxFileBytes` refusal, or cutting instead, failed no test: the over-limit test always stops at the pre-open `Stat` check | `TestHostReadRefusesAFileThatGrowsPastTheLimitAfterItsStat` (a 4 MiB file gains a byte after its `Stat`) |
| CR02-IR-F02 | Removing the post-open `IsRegular` check failed no test; a file swapped for a directory after its `Stat` would surface as a raw `is a directory` error a host cannot classify | `TestHostReadRefusesAFileSwappedForADirectoryAfterItsStat` |

**Closure verified by the implementer, who took no part in the fix** (2026-11-28): with each check mutated through `go test -overlay` the new test fails — F01 cut: `4194304 bytes, <nil>, want ErrFileTooLarge`; F02 check removed: `read …/victim.txt: is a directory, want ErrNotRegularFile` — and on the real code `go vet ./internal/toolset/` is clean and `go test -count=1 ./internal/toolset/ ./internal/editing/` passes. Status: **VERIFIED**.

Observation O1 (not a finding): a path that escapes the checkout has no exported sentinel; the Desktop shows it as a generic error with Core's message, as its design already says.

## Open items

- Host writes: separate Owner authorisation.
