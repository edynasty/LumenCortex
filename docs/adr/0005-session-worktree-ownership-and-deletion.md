# ADR-0005: Session worktree ownership, leases and deletion

- **Status:** Accepted (owner decisions D5 and Decision 3, 2026-10-15); implemented by W1, amended by the W1 follow-up (ignored files, discard digest, target lease for Apply) and by DT04-CR-19 (2026-12-03: unified `Expect` preconditions across Default/KeepBranch/Discard, Host API 1.3 `sessions.delete.confirm.v1`, tree witness + opaque `CheckoutIdentity`, recoverable quarantine vault closing the open-FD/cwd residual write window, branch deletion at the inspected tip, and stage/side-effect `CleanupEffectError` classification; amended 2026-12-04 by the DT04-CR-19 vault disposition: no Core deletion of vaulted data, configurable admission limits, no-replace restore, Host API 1.3 vault methods; amended 2026-12-04 by DT04-CR-19 Final Metadata Authority & Recovery Closure: flat vault storage with zero in-vault writes/deletions, Core-private write-once `<repoDir>/quarantine-meta/<id>.json` verified against live `CheckoutRootIdentity`, read-only drift projection, request-triggered recovery strictly inside the final Host authorization guard with monotonic `SideEffectStarted`, unified dirfd-pinned atomic no-replace renames across staging/rollback/publish/recovery/restore with pre-move capability probe, and symlink-safe restore containment)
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

### 5. Cleanup matrix

Applies to `RemoveSessionWorktree` (the session stays, unbound) and to `DeleteSession` (the session is deleted).

| Owner's worktree | default | `KeepBranch` | `Discard` (matching) |
|---|---|---|---|
| clean, no unapplied commits, no ignored entries | remove directory, delete branch | remove directory, keep branch | remove directory, delete branch |
| unapplied commits | `ErrWorktreeUnapplied` | remove directory, keep branch | force remove, delete branch |
| ignored entries (`.env`, `node_modules/`, build output) | `ErrWorktreeIgnored` | `ErrWorktreeIgnored`; with a matching `Expect`: remove directory with them, keep branch | force remove, delete branch |
| dirty (tracked or untracked) | `ErrWorktreeDirty` | `ErrWorktreeDirty` | force remove, delete branch |
| directory missing, branch absent | prune | prune | prune |
| directory missing, branch has unapplied commits | `ErrWorktreeUnapplied` | prune, keep branch | prune, delete branch |
| directory missing, branch applied | prune, delete branch | prune, keep branch | prune, delete branch |
| uncertain ownership | `ErrWorktreeOwnership` | touch nothing on disk; unbind/delete; report the retained path | `ErrWorktreeOwnership` |
| borrower | unbind only | unbind only | `ErrWorktreeBorrowed` |

Refusals are typed errors (`*WorktreeRefusal`) that carry the inspection (files, ignored entries, commits, HEAD, digest), so a host can show what to do next. When several rows apply, the first refusal in the order dirty → unapplied → ignored is returned, and the inspection lists all of them. Results list the ignored entries that were deleted.

### 6. Child sessions (owner Decision 3)

There is no blanket cascade. Deleting a session classifies its descendants (`session_relations`):

- **Temporary**: deleted together with the session. A descendant is temporary when its relation kind is `subagent`, its run lock is free, and it has no worktree or only borrows one. Read-only subagents cannot hold independent work.
- **Every other descendant**: the deletion is refused with `*DependentsError` (`ErrSessionHasDependents`), listing each session and its reason: `running`, `owns_worktree`, `uncertain_worktree`, or `independent` (another relation kind, such as a future execution task). Nothing has been written.

The user handles a dependent explicitly: finish it, or clean it up or delete it on its own. Retained execution tasks keep their own rows and provenance.

### 7. Execution and partial failure

SQLite, Git and the filesystem cannot be updated atomically, and deletion does not claim to be all-or-nothing. It runs in phases:

1. **Locks:** the run locks of the session and its temporary descendants, then the exclusive lease. Any conflict → error; nothing written.
2. **Preflight:** a fresh inspection, the descendant classification, the matrix and the discard check. Any refusal → typed error; nothing written.
3. **Disk:**
   - stop the LSP and MCP processes for the path;
   - two-phase recoverable quarantine vault: `git worktree move` of the checkout to a fresh `.lc-quarantine-<name>-<random>` beside it (one rename, same identity), gated beforehand by a dirfd no-replace capability probe (`checkVaultNoReplaceSupport`) whose rename source and target are only two empty directories in Core's private probe directory `<worktreeRoot>/.lc-noreplace-probe/{a,b}` (created once 0700, owned by Core's user, never removed; a symlinked, foreign-owned or group/other-writable probe directory is refused) — never the vault, a checkout or other user data — so filesystems lacking atomic no-replace fail closed with `ErrQuarantineRestoreUnsupported` before trapping any checkout in the vault, and the probe changes no vault item, control record or usage; `verifyQuarantine` proves the checkout still has the planned HEAD, digest, and identity, otherwise it is moved back (never over or into a recreated path) and the cleanup is refused; next the checkout is moved directly into the flat recoverable vault `<worktreeRoot>/.lc-quarantine-vault/<entryID>` via dirfd-pinned atomic no-replace renames at staging (`.staging-<entryID>`), rollback, and publish (admission limits from the global file's `worktreeQuarantine`, defaults 64 entries / 16 GiB, measured on disk over every item in `.lc-quarantine-vault/` including `.staging-`, legacy wrapper/purging items, and unrecognized entries; admission fails closed with `ErrQuarantineVaultFull` when a limit is reached and with `ErrQuarantineVaultUnaccountable` when some vault data cannot be measured; age never frees capacity). Every move into, inside or out of the vault (`moveVerifiedEntry`) is bound to an identity: the source name must be the verified object on the pinned parent immediately before the rename, and the object that arrived at the target must be it immediately after; otherwise it is moved back (no-replace) and the operation fails with `ErrQuarantineRestoreConflict`, reported as a side effect. POSIX `renameat`, `renameat2(RENAME_NOREPLACE)` and `renameatx_np(RENAME_EXCL)` protect only the destination and offer no source compare-and-rename, so a non-cooperating process can still pass another object through the target for that window; it cannot make Core report that object as the verified one, end its control record, or replace or lose data. Authoritative metadata is written once into Core's private control-state directory `<repoDir>/quarantine-meta/<entryID>.json` using `O_CREAT|O_EXCL|O_NOFOLLOW` random temp + atomic no-replace rename and verified against live `CheckoutRootIdentity` on read; the directory is trusted only while it is a real directory owned by Core's user and not group/other-writable (otherwise every item reads as `unrecognized` and nothing in it is created or removed). Metadata files are read with `fstatat` type check, `O_NONBLOCK|O_NOFOLLOW` open, same-inode regular-file check and a 1 MiB bound, so a FIFO, device, symlink or oversized object is reported as unreadable instead of blocking under the vault lock. A record ends only when the Core operation that fulfilled it completes — the admission's own rollback, a staged recovery, or a restore of its verified checkout — and only while the record name is still the file Core wrote or read (same inode); temporary `.tmp-*` files are removed only by the write that created them, by identity. Core performs **zero** writes, renames-in-place, or deletions inside `.lc-quarantine-vault/`. Its standalone tree witness is re-verified post-move (rolling back on late open-FD/`cwd` writes before commit via atomic dirfd no-replace), and `git worktree prune --expire now` drops the detached registration. Any late open-FD or `cwd` write after detach lands intact in the vault and is projected read-only as `drifted` without mutating disk or following symlinks; it stays recoverable via `RestoreQuarantinedWorktree`. Legacy wrapper items (`<id>/{checkout/,meta.json}` / `.purging-`) remain discoverable read-only without following symlinks, are never deleted or trusted for `OriginalPath`/Host workspace authority, and restore whole-item to a recovery path or explicit CLI destination. The vault is a retention area, not a deletion queue: `PurgeQuarantinedWorktree` is refused for every item (`ErrQuarantinePurgeRefused`); maintenance (`PruneQuarantinedWorktrees`) deletes nothing — neither inside `.lc-quarantine-vault/` nor in `<repoDir>/quarantine-meta/` (an item that is not visible now, e.g. a vault moved aside or an unmounted volume, keeps its record) — and reports items past `reminderDays` as due for user disposition. Restore uses dirfd-pinned atomic no-replace (`renameatx_np(RENAME_EXCL)` on macOS, `renameat2(RENAME_NOREPLACE)` on Linux; refused with `ErrQuarantineRestoreUnsupported` elsewhere) and never creates a directory: an implicit restore targets a direct child of the pinned worktree root, an explicit destination's parent must already exist and is pinned, checked on that descriptor to be outside the vault, and renamed into directly. Host API 1.3 exposes `worktree.quarantine.list|inspect|restore` (capabilities `worktrees.quarantine.read.v1` / `worktrees.quarantine.restore.v1`), scoped strictly to control-verified items of the served workspace; there is no Host API deletion. Request-triggered crash recovery (`recoverQuarantine` + `recoverStagedVaultEntries`) for an interrupted `SIGKILL` cleanup runs strictly **inside** the final Host authorization boundary (revoked grants refuse before any disk move with `ProvablyPreEffect=true`; once recovery moves anything, `SideEffectStarted=true` is monotonically retained across all subsequent failure stages);
   - delete the branch when the plan says so, only at the inspected tip (`update-ref -d` with the old value) and never while another worktree has it checked out;
   - failures at every stage are wrapped in `CleanupEffectError` (`ClassifyCleanupError`) recording exact `DeleteStage` and side effects (`SideEffectStarted`, `DirectoryRemoved`, `Quarantined`, `QuarantineKept`, `PrivacyFenced`) so durable receipt ledgers classify `rejected` vs `outcome_unknown` vs `cleanup_pending` by execution stage rather than error sentinel alone.
4. **Database:** one transaction that deletes the session and its temporary descendants (`DeleteSession`), or removes the `runtime` key (`RemoveSessionWorktree`).
5. Journal entry; lock files removed (`DeleteSession`); locks released.

**Recovery.** Disk work precedes the database write, so a failure or crash in step 3 or 4 leaves the session row in place, bound to a worktree that is missing or partly cleaned. `Start` reports `ErrWorktreeMissing`. Retrying the same operation converges through the "directory missing" rows of the matrix.

A `Discard` interrupted after the directory was removed needs a fresh authorization: the status digest of a missing directory differs from the one the user confirmed. The retry is shown the branch and its commits before anything else is destroyed.

### 8. Missing worktree

- If a bound directory does not exist, `Start`, `RunAgent` and other uses of the session workspace return `*WorktreeMissingError` (`ErrWorktreeMissing`). The error carries the path, the branch and whether the branch still exists.
- The host can detach with `RemoveSessionWorktree`, whose matrix protects a branch that has unapplied commits.
- Recreating the directory from the branch is not part of W1.

## Invariants

- No Core operation removes a worktree directory or branch that holds uncommitted changes, unapplied commits or ignored files, except under an explicit `KeepBranch` (which keeps the commits on the branch, is refused for uncommitted changes, and deletes ignored entries only under a matching `Expect`) or a `Discard` whose expected state matches the state found under the exclusive lease and again in quarantine. The safe default never destroys anything Git cannot restore.
- At most one Apply writes the main checkout at a time, across sessions and processes.
- No borrower or uncertain binding causes removal of a worktree directory or branch.
- No worktree is removed, discarded or applied while any agent run or worktree-writing host operation, in any process, holds its lease.
- Deletion never removes a running, worktree-owning or non-subagent descendant.

## Limits

- `git worktree remove` deletes **ignored** files without `--force`, although `git status` reports the tree clean. Core therefore lists them and refuses the default and a bare `KeepBranch`. A matching `Expect` or `Discard` removes them; the list is capped at `MaxStatusBytes` (`IgnoredTruncated`), and a truncated list binds no confirmation.
- The tree witness uses metadata, not contents. On darwin and Linux an in-place rewrite changes the inode's ctime, which an unprivileged writer cannot set back; on other platforms only path, mode, size and mtime are covered.
- The two-phase quarantine vault closes both the path-resolution window and the external-process open-FD/`cwd` residual write window: Core never unlinks unverified files during cleanup, catches pre-commit mutations via post-move witness verification, preserves post-detach mutations intact in the vault, never unlinks vaulted data or control records from maintenance (purge refused), and bounds what it admits with configurable limits (`ErrQuarantineVaultFull`, `ErrQuarantineVaultUnaccountable`). Disk space of a removed checkout is released only when the user restores the item and deletes it themselves. A worktree with submodules or a locked worktree cannot be moved, so its removal is refused.
- Vault moves are identity-checked immediately before and after each rename, not compare-and-renamed: no POSIX or Darwin/Linux rename primitive binds the source inode. A non-cooperating process that swaps the source name inside that window gets its object moved and moved back, and the operation is refused; data is never replaced or lost, and Core never reports the swapped object as restored. Control records and the probe directory are trusted on owner/mode of Core's own state directories, which bounds them to processes running as another user; a process running as the same user can always replace them, and then items read as `unrecognized` and stay restorable to a recovery path.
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
