# ADR-0005: Session worktree ownership, leases and deletion

- **Status:** Accepted (owner decisions D5 and Decision 3, 2026-10-15); implemented by W1, amended by the W1 follow-up (ignored files, discard digest, target lease for Apply), by DT04-CR-19 (2026-12-03: unified `Expect` preconditions across Default/KeepBranch/Discard, Host API 1.3 `sessions.delete.confirm.v1`, tree witness + opaque `CheckoutIdentity`, branch deletion at the inspected tip, and stage/side-effect `CleanupEffectError` classification), by the 2026-12-04 vault disposition & metadata authority closures (no Core deletion of vaulted data; read-only drift projection; Core-private write-once `<repoDir>/quarantine-meta/<id>.json` verified against live `CheckoutRootIdentity`), and **amended 2026-12-05 by DT04-CR-19 Final Safety Scope Closure (Sol Option A)**: because POSIX `renameat` / `renameat2(RENAME_NOREPLACE)` / `renameatx_np(RENAME_EXCL)` cannot provide atomic source-identity compare-and-rename under same-UID external writers, Core explicitly contracts automated checkout/vault directory moves, automated interrupted-quarantine recovery moves, and automated vault restore (CLI and Host API 1.3 `worktree.quarantine.restore`) to fail closed pre-effect (`ErrWorktreeAutoMoveUnsupported` / `ErrQuarantineRestoreUnsupported`, Host `NOT_SUPPORTED` + `worktree_auto_move_unsupported`) before the first untrusted filesystem move, while preserving all non-destructive operations, post-local-removal session/branch cleanup, and read-only vault visibility/diagnostics.
- **Date:** 2026-10-15
- **Owners:** project owner
- **Supersedes:** none. Amends design §4.2, §4.3, §7 and §8.2 (adds W1/W2 ahead of M3.1)
- **Superseded by:** none

## Context

The architecture review (`../../../LumenCortex-architecture-audit/design/handoffs/product-architecture-review-2026-10-15.md`) verified the following against the public `runtime` API at `2c5fe7b`. The probes are in `../../../LumenCortex-architecture-audit/design/verify/product-review-2026-10-15/`.

- **P1:** `DeleteSession` leaves the worktree directory and its `lumencortex/<id>` branch behind.
- **P2:** `RemoveSessionWorktree` deletes the worktree of a running session. Only Desktop guards against this, and only for runs in its own process.
- **P4:** a read-only subagent copies its parent's `runtime` binding. `RemoveSessionWorktree(child)` then deletes the parent's worktree, and the parent stays bound to a missing path.
- **P5:** a parent run ends while its child keeps running in the parent's worktree. The parent's run lock no longer protects that worktree.

## Decision

### 1. Owner, borrower, uncertain

The `runtime` core key gains `owner`. A session's role for its bound worktree is:

- **owner**: `owner` equals the session id. For rows written before W1 (no `owner`), the worktree directory name equals the session id.
- **borrower**: `owner` names another session. For older rows, the directory name is the id of another session bound to the same path.
- **uncertain**: anything else.

Rules by role:

- `AttachWorktree` writes `owner = session`.
- A read-only subagent copies its parent's binding with the parent's owner.
- Only the owner may remove, discard or apply. A borrower may only unbind (`ErrWorktreeBorrowed` for discard and apply).

Ownership is re-checked against Git under the exclusive lease, before anything destructive. If the directory exists, `git worktree list` must register it with the bound branch. Otherwise the worktree is **uncertain**: unregistered, a different branch, or a detached HEAD.

### 2. Worktree lease

- **The lock.** A `runlock` file in the run directory, id `wt_<worktree directory name>`. The directory name is a session id, because every managed worktree is `<worktreeRoot>/<owner id>`.
- **Shared holders**, for the whole operation:
  - every agent run whose workspace is a worktree: owner or borrower, `Start` or `RunAgent`;
  - host operations that write in the worktree: `RunShell`, and the session Git stage/unstage/revert/commit operations.
- **Exclusive holders**: remove, discard, apply, and the deletion of the owner.
- A held lease → `ErrWorktreeBusy`; nothing has been written.
- **Lock order:** `db.lock` → session run lock(s) → lease. Every acquisition is non-blocking, so no deadlock is possible.
- The binding is re-read and the directory is checked **after** the lease is acquired. A holder therefore never acts on a worktree that was removed while it was waiting.

**Lease file lifecycle**

- The file is created on first use.
- It is kept across remove and re-attach.
- It is deleted only after the owner session is deleted. A later process that opens a stale descriptor finds no directory and no session, and fails.
- flock locks belong to the open file description and are released on process death, `kill -9` included (`internal/runlock`).

**Target checkout lease.** Apply writes the main checkout, which no worktree lease covers. Apply therefore also takes an exclusive `runlock` with id `target_checkout`, from before the plan until after the cherry-pick. A held lease → `ErrWorktreeBusy` before any git command runs.

Without it, concurrent Applies from independent sessions collided on git's `index.lock` or sequencer: 36 of 40 probe pairs failed with raw git errors. The loser's failure path ran `git cherry-pick --abort`, which can abort the winner's sequence.

`GitCherryPick` refuses when the checkout already has a cherry-pick, revert, merge or rebase in progress, so its abort only ever undoes a pick it started.

Runs in the main workspace (local runtime) do not take this lease. Apply's target-dirty check is their only guard.

### 3. Run lock

`AttachWorktree`, `RemoveSessionWorktree`, `ApplySessionWorktree` and `DeleteSession` take the session's run lock (`ErrRunHeld`) before the lease.

### 4. Inspection and authorization

`InspectSessionWorktree(ctx, id)` is a read without locks. It returns:

- role and owner; path and branch;
- whether the directory exists and is registered;
- HEAD: the worktree's HEAD, or the branch tip when the directory is missing;
- the dirty files, including untracked ones;
- the ignored entries that removing the directory would delete, with a fully ignored directory as one `dir/` entry (`git status --ignored=traditional --untracked-files=normal`);
- a status digest: SHA-256 over both git listings plus the size, mode and mtime of every listed path. Editing a file that was already listed therefore also makes a discard stale;
- the unapplied commits.

**Unapplied commits** are `git cherry <main checkout HEAD> <worktree HEAD>`: commits whose patch is not in the main checkout's current HEAD. This is deliberately conservative: work applied only to another branch counts as unapplied.

**Options**: `WorktreeCleanup{KeepBranch bool; Expect *WorktreeExpectation{RuntimeKind, Role, Path, Branch, CheckoutIdentity, Head, StatusDigest, HasIgnored}; Discard *WorktreeDiscard{ExpectHead, ExpectStatusDigest}}`.

- `KeepBranch` and `Discard` are mutually exclusive. `Expect` is accepted uniformly across `Default`, `KeepBranch`, and `Discard` (and on both `DeleteSession` and `RemoveSessionWorktree`), binding cleanup to user-confirmed target preconditions without widening mode authority (`Default+Expect` still refuses dirty files, unapplied commits, and ignored files). Empty `Expect` or conflicting `Discard+Expect` fails with `ErrInvalidCleanupOptions`.
- `Discard` is performed only if a fresh inspection under the exclusive lease returns the same HEAD and digest (plus any accompanying `Expect` fields); otherwise → `ErrDiscardStale`. A confirmation therefore never destroys work the user was not shown.
- `KeepBranch` deletes ignored entries only under a complete `Expect` witness (`Head` and `StatusDigest`, checked under the exclusive lease; `ErrWorktreeChanged` when stale). A bare `KeepBranch`, which is all a Host API 1.0–1.2 client can send, is refused with `ErrWorktreeIgnored` when the checkout has ignored entries or `IgnoredTruncated` (DT04-CR-19). Host API 1.3 (`sessions.delete.confirm.v1`) carries `Expect`, reports actual deleted `IgnoredFiles` and `Quarantined`, and delivers sanitized `WorktreeRefusalDetails` on opt-in without leaking raw host paths.
- The status digest covers both Git listings, the listed paths, and a tree witness: the checkout directory's device and inode (exposed externally only as opaque `CheckoutIdentity`) and, for every entry below it (ignored directories included, links not followed), its path, mode, size, mtime, inode and ctime. A truncated ignored listing, or a tree past the witness bound (2^19 entries, depth 256), cannot bind a confirmation: `Discard` and checkout-bound `Expect` are refused with `ErrWorktreeUnbindable`.

### 5. Cleanup matrix (Amended 2026-12-05 — Sol Option A Safety Scope Closure)

Applies to `RemoveSessionWorktree` (the session stays, unbound) and to `DeleteSession` (the session is deleted).

Because POSIX offers no atomic source-identity compare-and-rename primitive under same-UID concurrent processes, Core **refuses pre-effect** (`ErrWorktreeAutoMoveUnsupported`, `ProvablyPreEffect=true`, `SideEffectStarted=false`, Host `NOT_SUPPORTED` / `worktree_auto_move_unsupported`) for any plan that would move or remove an existing checkout directory or perform automated recovery of an interrupted sibling quarantine / `.staging-` vault entry. All preconditions (`dirty`, `unapplied`, `ignored`, `Expect`/`Discard` staleness, `uncertain`/`borrower`, `busy`, `dependents`, Host grants) continue to run before the capability boundary.

| Owner's worktree | default | `KeepBranch` | `Discard` (matching) |
|---|---|---|---|
| directory exists, clean, no unapplied commits, no ignored entries | `ErrWorktreeAutoMoveUnsupported` (pre-effect; remove directory locally, then retry) | `ErrWorktreeAutoMoveUnsupported` (pre-effect) | `ErrWorktreeAutoMoveUnsupported` (pre-effect) |
| directory exists, unapplied commits | `ErrWorktreeUnapplied` | `ErrWorktreeAutoMoveUnsupported` (pre-effect) | `ErrWorktreeAutoMoveUnsupported` (pre-effect) |
| directory exists, ignored entries | `ErrWorktreeIgnored` | `ErrWorktreeIgnored`; with matching `Expect`: `ErrWorktreeAutoMoveUnsupported` (pre-effect) | `ErrWorktreeAutoMoveUnsupported` (pre-effect) |
| directory exists, dirty (tracked or untracked) | `ErrWorktreeDirty` | `ErrWorktreeDirty` | `ErrWorktreeAutoMoveUnsupported` (pre-effect) |
| interrupted sibling `.lc-quarantine-*` or vault `.staging-*` pending | `ErrWorktreeAutoMoveUnsupported` (pre-effect; files & control record preserved) | `ErrWorktreeAutoMoveUnsupported` (pre-effect) | `ErrWorktreeAutoMoveUnsupported` (pre-effect) |
| directory missing (removed locally), Git registration still exists | `ErrWorktreeRegistrationPending` (pre-effect; inspect `git worktree list` and resolve registration locally, then retry) | `ErrWorktreeRegistrationPending` (pre-effect) | `ErrWorktreeRegistrationPending` (pre-effect) |
| directory missing & registration absent, branch absent | no disk change (`DirectoryRemoved=false`, `BranchDeleted=false`) | no disk change (`DirectoryRemoved=false`, `BranchDeleted=false`) | no disk change (`DirectoryRemoved=false`, `BranchDeleted=false`) |
| directory missing & registration absent, branch has unapplied commits | `ErrWorktreeUnapplied` | keep branch (`DirectoryRemoved=false`, `BranchKept=true`) | delete branch at inspected tip (`DirectoryRemoved=false`, `BranchDeleted=true`) |
| directory missing & registration absent, branch applied | delete branch at inspected tip (`DirectoryRemoved=false`, `BranchDeleted=true`) | keep branch (`DirectoryRemoved=false`, `BranchKept=true`) | delete branch at inspected tip (`DirectoryRemoved=false`, `BranchDeleted=true`) |
| uncertain ownership | `ErrWorktreeOwnership` | touch nothing on disk; unbind/delete; report the retained path (`DirectoryRemoved=false`) | `ErrWorktreeOwnership` |
| borrower | unbind only (`DirectoryRemoved=false`) | unbind only (`DirectoryRemoved=false`) | `ErrWorktreeBorrowed` |

Refusals are typed errors (`*WorktreeRefusal`) that carry the inspection (files, ignored entries, commits, HEAD, digest), so a host can show what to do next. When several rows apply, the first refusal in the order dirty → unapplied → ignored → auto-move-unsupported → registration-pending is returned, and the inspection lists all of them. Core never silently converts a refused delete into an unbind or retain, never executes repository-wide `git worktree prune` during per-session Delete/Remove, never reports `DirectoryRemoved=true` when the directory exists or was already absent, and never reports `BranchDeleted=true` when no branch was deleted.

### 6. Child sessions (owner Decision 3)

There is no blanket cascade. Deleting a session classifies its descendants (`session_relations`):

- **Temporary**: deleted together with the session. A descendant is temporary when its relation kind is `subagent`, its run lock is free, and it has no worktree or only borrows one. Read-only subagents cannot hold independent work.
- **Every other descendant**: the deletion is refused with `*DependentsError` (`ErrSessionHasDependents`), listing each session and its reason: `running`, `owns_worktree`, `uncertain_worktree`, or `independent` (another relation kind, such as a future execution task). Nothing has been written.

The user handles a dependent explicitly: finish it, or clean it up or delete it on its own. Retained execution tasks keep their own rows and provenance.

An execution child or native recovery successor claims its first Run through the durable
Run admission under its run lock, before preparation can have effects. A worktree plan is
recorded before Git provisioning and is unusable until its binding commits. Once a bound
child claims an attempt, `BeginRun` commits the first Run, epoch and any successor command
result together. An explicit transient refusal before preparation may release its own claim;
an interrupted or failed settlement never makes the child eligible again. On definitive
refusal, the Abort metadata and checkpoint commit together. Until that commit, an unresolved
admission at epoch zero is neither a started Run nor a recorded Abort. Its binding and
command still identify the retained resources; restart never replays the attempt. Inspect
the recorded binding, resolve any owned checkout and its target Git registration locally,
then use the guarded unstarted discard or privacy deletion. A recovery command cannot
allocate a replacement for its aborted or unresolved successor.

### 7. Execution and partial failure

SQLite, Git and the filesystem cannot be updated atomically, and deletion does not claim to be all-or-nothing. It runs in phases:

1. **Locks:** the run locks of the session and its temporary descendants, then the exclusive lease. Any conflict → error; nothing written.
2. **Preflight:** a fresh inspection, the descendant classification, the matrix and the discard check. Any refusal → typed error; nothing written.
3. **Disk (Sol Option A — No Automated Checkout or Vault Moves):**
   - Core **never** calls `git worktree move`, `git worktree remove`, or vault staging/publish/recovery/restore renames on any user checkout or quarantine vault item. Any cleanup plan with `plan.remove == true` or any historical interrupted sibling quarantine / vault `.staging-` record is refused **pre-effect** (`ErrWorktreeAutoMoveUnsupported`, `ProvablyPreEffect=true`, `SideEffectStarted=false`) strictly inside the final Host authorization guard (when invoked through Host) without touching disk, user files, branches, vault items, or control records.
   - Similarly, `AttachWorktree` never invokes automated `git worktree remove` rollback if binding persistence fails after checkout creation; it preserves the created directory intact and returns `ErrWorktreeAutoMoveUnsupported` guidance for local disposal.
   - When the checkout directory is already absent on disk (e.g. removed locally by the user) while its Git worktree registration still exists, Core **never** executes repository-wide `git worktree prune --expire now` (which removes all eligible missing registrations across the entire repository, including unrelated detached HEAD references and other sessions' metadata) and never falls back to an unguarded `git worktree remove <missing-path>`. Instead, Core refuses **pre-effect** (`ErrWorktreeRegistrationPending`, `ProvablyPreEffect=true`, `SideEffectStarted=false`, Host `PRECONDITION_FAILED` / `worktree_registration_pending`) before job cancellation, service shutdown, privacy fencing, or session deletion, preserving the Session, binding, branch, and all Git registrations and returning truthful local-maintenance guidance (`SOL-CR19-SCOPE-01` / `OPUS-SCOPE-01`). Once both the checkout directory and its Git worktree registration are absent, Core stops workspace LSP/MCP services and deletes the target branch (if the plan authorizes it) only at the inspected tip (`update-ref -d` with the old value) and never while another worktree has it checked out, truthfully reporting `DirectoryRemoved=false` and the exact `BranchDeleted`/`BranchKept` outcome.
   - **Historical Vault Retention & Read-Only Visibility:** Existing items inside `<worktreeRoot>/.lc-quarantine-vault/` (including `.staging-`, legacy wrapper/purging items, drifted items, and unrecognized entries) and their Core-private write-once control records `<repoDir>/quarantine-meta/<entryID>.json` remain **read-only, discoverable, accounted, and preserved**. Vault root reads use `openDirNoFollow` (`O_RDONLY|O_DIRECTORY|O_NONBLOCK|O_CLOEXEC|O_NOFOLLOW`) + `readDirNamesFromFD` so a FIFO or symlink at `.lc-quarantine-vault` fails closed without blocking under `vaultLock` (`NEON-AC-OBS-01`). `PurgeQuarantinedWorktree` is refused (`ErrQuarantinePurgeRefused`); `PruneQuarantinedWorktrees` deletes nothing (neither inside the vault nor in `quarantine-meta/`) and reports items past `reminderDays` as due for user disposition. Automated restore (`RestoreQuarantinedWorktree`, `RestoreWorkspaceQuarantinedWorktree`, CLI `worktree quarantine restore`) validates input and item existence/ownership read-only and refuses pre-effect with `ErrQuarantineRestoreUnsupported` before any destination open, mkdir, rename, or control-record deletion. Host API 1.3 exposes read-only `worktree.quarantine.list|inspect` (`worktrees.quarantine.read.v1`) scoped strictly to control-verified items of the served workspace; `worktree.quarantine.restore` (`worktrees.quarantine.restore.v1`) is explicitly listed as unsupported and rejected at admission with `NOT_SUPPORTED`.
   - Failures at every stage are wrapped in `CleanupEffectError` (`ClassifyCleanupError`) recording exact `DeleteStage` and side effects (`SideEffectStarted`, `DirectoryRemoved`, `Quarantined`, `QuarantineKept`, `PrivacyFenced`) so durable receipt ledgers classify `rejected` vs `outcome_unknown` vs `cleanup_pending` by execution stage rather than error sentinel alone.
4. **Database:** one transaction that deletes the session and its temporary descendants (`DeleteSession`), or removes the `runtime` key (`RemoveSessionWorktree`).
5. Journal entry; lock files removed (`DeleteSession`); locks released.

**Recovery.** Disk work precedes the database write, so a failure or crash in step 3 or 4 leaves the session row in place, bound to a worktree that is missing or partly cleaned. `Start` reports `ErrWorktreeMissing`. Retrying the same operation converges through the "directory missing" rows of the matrix.

A `Discard` interrupted after the directory was removed needs a fresh authorization: the status digest of a missing directory differs from the one the user confirmed. The retry is shown the branch and its commits before anything else is destroyed.

### 8. Missing worktree

- If a bound directory does not exist, `Start`, `RunAgent` and other uses of the session workspace return `*WorktreeMissingError` (`ErrWorktreeMissing`). The error carries the path, the branch and whether the branch still exists.
- The host can detach with `RemoveSessionWorktree`, whose matrix protects a branch that has unapplied commits.
- Recreating the directory from the branch is not part of W1.

## Invariants

- Core does not automatically remove or move a checkout directory. For a checkout already removed locally and with its target Git registration resolved, only the authorized branch action may proceed, at the inspected tip; `KeepBranch` retains the branch.
- At most one Apply writes the main checkout at a time, across sessions and processes.
- No borrower or uncertain binding causes removal of a worktree directory or branch.
- No worktree is removed, discarded or applied while any agent run or worktree-writing host operation, in any process, holds its lease.
- Deletion never removes a running, worktree-owning or non-subagent descendant.

## Limits

- `git worktree remove` can delete **ignored** files without `--force`, even when `git status` is clean. Core lists ignored entries (bounded by `MaxStatusBytes`, with `IgnoredTruncated`) for a refusal or confirmation. Neither a matching `Expect` nor `Discard` authorizes automatic directory removal or movement under Sol Option A.
- The tree witness uses metadata, not contents. On darwin and Linux an in-place rewrite changes the inode's ctime, which an unprivileged writer cannot set back; on other platforms only path, mode, size and mtime are covered.
- **Sol Option A Safety Scope Closure (2026-12-05):** No POSIX, Darwin, or Linux rename primitive provides atomic source-identity compare-and-rename (`(dev, ino)` CAS) or atomic destination-parent ancestry pinning under same-UID external writers, and compensation rollback after a non-CAS rename cannot restore authorization or prevent third-object kidnapping / cross-workspace stranding (`NEON-AC-01`–`04`, `SOL-CR19-AC-02`). Rather than relaxing the frozen source-identity and cross-workspace authorization invariants or relying on non-atomic compensation, Core explicitly refuses automated checkout removal/quarantine admission, automated interrupted-recovery moves, and automated vault restore before the first filesystem move. Per-session cleanup also never runs repository-wide `git worktree prune --expire now`, refusing missing-checkout sessions with `ErrWorktreeRegistrationPending` while their Git worktree registration still exists (`SOL-CR19-SCOPE-01` / `OPUS-SCOPE-01`). Automated directory migration/restore is explicitly deferred to a future architecture only if an isolated trust boundary or kernel-enforced atomic authority exists. Until then, users remove unwanted checkout directories and resolve target Git worktree registrations (or inspect/recover historical vault directories) locally, after which Core performs target-scoped tip-CAS branch deletion and session deletion.
- A worktree is **not an operating-system sandbox**. The lease coordinates LumenCortex processes; it cannot stop an external process or a user editing the directory. Trusted commands such as `shell` and evaluator checks run with the user's filesystem and network access.
- The "unapplied" test compares against the main checkout's current HEAD only.
- flock on network filesystems is unreliable (design R2).

## Alternatives considered

- **Run lock only:** insufficient, because a borrower can run after the owner's run has ended (P5).
- **Keep the branch by default:** rejected by the owner. Retention is the explicit `KeepBranch`.
- **Cascade deletion to all descendants:** rejected by the owner (Decision 3).
- **Reference counts in SQLite:** a crash leaves the counts stale, whereas kernel locks are released on process death.

## Consequences

- `RemoveSessionWorktree` and `DeleteSession` take `WorktreeCleanup` and return results. Desktop W2 is paired: a delete/remove dialog built on `InspectSessionWorktree`, and removal of Desktop's in-process guard.
- New CLI commands: `lcx-go worktree inspect`, `worktree remove [--expect HEAD DIGEST | --keep-branch [HEAD DIGEST] | --discard HEAD DIGEST]`, `worktree quarantine <list|inspect|restore|prune>` (`purge` is kept only to print the refusal), and `session-delete` with the same cleanup flags.
- No schema change. `owner` is a field inside the existing `runtime` core key, and older rows are classified by the rule in §1.

## Validation (W1)

Tests use real temporary Git repositories:

- P1, P2 and P4 inverted;
- every cell of the matrix, including the missing directory, uncertain ownership and a stale discard;
- a borrower holding the lease after the owner's run ended → busy;
- a lease held by a second `Engine` and by a separate process → busy, then free after `kill -9`;
- descendant classification;
- retry after a partial cleanup;
- `ErrWorktreeMissing` at Start.

Then `go test -count=1 ./...`, `go build ./...` and `go vet ./...`.
