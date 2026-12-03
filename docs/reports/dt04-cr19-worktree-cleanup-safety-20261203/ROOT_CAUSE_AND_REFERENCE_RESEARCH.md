# DT04-CR-19 — Root cause and reference research

Baseline: Core `9ccc20075de0f07d472e2d250348a4cb66df616c` (tree `e593758203bd14fa50c567178dd4fd956f8f8f9b`). Evidence levels: **EXEC** = reproduced by a test run in this task; **SRC** = read in source, not executed; **NV** = not verified.

## 1. Reproduced losses (EXEC, `logs/01-red-base-9ccc2007.log`)

Probe `probes/cr19_red_probe.go.txt` uses only the pre-fix API and real temporary Git repositories.

| Probe | Pre-fix result on `9ccc2007` |
|---|---|
| `TestCR19ProbeBareKeepBranchAfterTheCheck` (Round 5 / residual window shape) | `.env` written after the user's check deleted by `KeepBranch`; Core result `IgnoredFiles:[.env]` |
| `TestCR19ProbeDiscardAfterNestedIgnoredFile` | a confirmed `Discard` destroyed a file created later inside an ignored directory |
| `TestCR19ProbeDiscardAfterSameSizeRewrite` | a same-size rewrite with mtime restored was not detected; `Discard` destroyed it |
| `TestCR19ProbeDiscardAfterCheckoutReplaced` | a copied replacement checkout inherited the old `Discard` confirmation |
| `TestCR19HostKeepBranchCannotDeleteIgnoredEntries` (Host 1.2 shape) | `session.delete {keepBranch:true}` succeeded and deleted `.env` |

The original Desktop probe `TestOpusTCResidualWindowAfterRereadIsCoreCR19` (Desktop `3170af81`, embedded Core `9ccc2007`) failed in the targeted-closure evidence (`bench/evidence/desktop-hb-s08-targeted-closure-opus-20261203/logs/04-core-cr19-residual-window.log`, recorded on `975a1a51` + closure diff). It was re-run here only against the candidate (§ consumer evidence in `CR19_ACCEPTANCE_MATRIX.md`).

## 2. Root causes (SRC, confirmed by the EXEC probes)

1. **Only `Discard` carried a confirmation.** `planCleanup` honoured `KeepBranch` without any expectation, and the matrix row "ignored entries / KeepBranch" was "remove directory with them". `git worktree remove` without `--force` deletes ignored files although `git status` is clean, so a bare `KeepBranch` destroyed whatever ignored content existed under Core's lease, inspected or not.
2. **The status digest did not cover ignored directory contents.** `GitWorktreeStatus` hashed the porcelain listings and size/mode/mtime of each listed path. A fully ignored directory is listed once as `dir/`, so its contents, and any same-size rewrite with a restored mtime, were invisible.
3. **No checkout identity.** The digest bound listings, not the directory: a replaced checkout with equal listings matched.
4. **Last check → irreversible step window.** The lease inspection was followed by LSP/MCP stop and `git worktree remove` on the bound path; a writer resolving the path could add data between them.
5. **Branch deletion without CAS on the default path.** `GitDeleteBranch` ran `git branch -D`; a tip that moved after inspection was deleted.

### `IgnoredFiles:[]` in the Desktop result

Core's own result listed the deleted entry (`IgnoredFiles:[.env]`, probe log above). `hostapi.DeleteSessionResult` (frozen 1.0–1.2) has no `ignoredFiles` field, and `host/handlers.go` `handleDeleteSession` does not map one, so Desktop's adapter fills its own `WorktreeCleanupResult.IgnoredFiles` with nothing. Cause: **the Host API does not carry the field**, not a stale Core inspection and not an unrecorded deletion. Desktop's empty list must not be read as "nothing ignored was deleted" (see `DESKTOP_CONSUMER_HANDOFF.md`).

## 3. Production call sites (SRC)

All destructive owner cleanups go through one function: `cleanupOwnedWorktree` → `planCleanup` → `executeCleanup` (`runtime/worktree_safety.go`).

- `Engine.RemoveSessionWorktree` (CLI `worktree remove`, Desktop unbind)
- `Engine.DeleteSession` (CLI `session-delete`)
- `Engine.DeleteHostSession` (Host `session.delete`, under `mutationGuard`)
- provision-receipt compensation (`deleteSession(…, receipt)`, unstarted-only, own receipt check)

## 4. Reference implementations

| Reference | Level | What it does | Relevance |
|---|---|---|---|
| Git 2.54.0 `git worktree remove` | EXEC | refuses dirty/untracked without `--force`; deletes ignored files without `--force` | cause 1 |
| Git `git worktree move` | EXEC | one rename + registration update; refuses a locked worktree (`fatal: cannot move a locked working tree`, exit 128); moves *into* an existing directory instead of refusing | quarantine primitive; destination guard added in `GitMoveWorktree` |
| Git `git update-ref -d <ref> <old>` | SRC (git docs) + EXEC via `TestCR19BranchDeletionIsBoundToTheInspectedTip` | deletes only while the ref has the old value | branch CAS (existing `GitDeleteBranchAt`) |
| OMP 18.13.3 `pi-coding-agent/src/session/session-worktree.ts` | SRC | re-snapshots against an approved fingerprint (head, tip, `status --untracked-files=all`, size+mtime per listed path), then `worktreeRemove(path, force=true)`; branch `deleteBranch(…, force)` unless moved | same confirm-then-recheck shape as option A; ignored entries are not in the fingerprint and force-remove deletes them; no quarantine; no ref CAS |
| Claude Code, Codex | NV | not installed locally; no source checked | not cited as evidence |
